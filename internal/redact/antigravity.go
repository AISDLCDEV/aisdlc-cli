package redact

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// antigravityBrain is where Google Antigravity (the desktop app and `agy`, 2026-11) keeps one folder per conversation:
// ~/.gemini/antigravity/brain/<conversation id>/. Each holds .system_generated/logs/transcript_full.jsonl (and
// transcript.jsonl, the same steps with long fields cut), one step per line, written as the conversation runs.
// Antigravity's conversation databases (conversations/<id>.db, protobuf in SQLite) are never opened.
func antigravityBrain() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".gemini", "antigravity", "brain")
}

// AntigravityTranscripts converts this mission folder's Antigravity conversations with steps since the session's start
// into the shared format, written to <missionDir>/.aisdlc/agent-sessions/antigravity-<id>.jsonl (git-ignored, 0600)
// for the usual preview and consent. A transcript does not name its workspace (that is in Antigravity's SQLite
// summaries), so a conversation is this folder's when the paths it touches (tool arguments, the learner's active
// document, file:// links) are mostly inside the folder.
func AntigravityTranscripts(missionDir string, since time.Time) []string {
	brain := antigravityBrain()
	if brain == "" {
		return nil
	}
	dirs := []string{filepath.Clean(missionDir)}
	if real, err := filepath.EvalSymlinks(missionDir); err == nil && real != dirs[0] {
		dirs = append(dirs, real)
	}
	convs, _ := filepath.Glob(filepath.Join(brain, "*", ".system_generated", "logs"))
	outDir := filepath.Join(missionDir, ".aisdlc", "agent-sessions")
	var written []string
	for _, logs := range convs {
		raw, err := os.ReadFile(filepath.Join(logs, "transcript_full.jsonl"))
		if err != nil {
			if raw, err = os.ReadFile(filepath.Join(logs, "transcript.jsonl")); err != nil {
				continue
			}
		}
		if !antigravityInFolder(raw, dirs) {
			continue
		}
		id := filepath.Base(filepath.Dir(filepath.Dir(logs)))
		events := AntigravityEvents(id, raw, dirs[0], since, "")
		if len(events) == 0 {
			continue
		}
		if err := os.MkdirAll(outDir, 0o700); err != nil {
			return written
		}
		path := filepath.Join(outDir, "antigravity-"+nonAlnum.ReplaceAllString(id, "_")+".jsonl")
		if os.WriteFile(path, []byte(MarshalEvents(events)), 0o600) == nil {
			written = append(written, path)
		}
	}
	sort.Strings(written)
	return written
}

// antigravityPath finds absolute paths: after file://, a quote, a space or `=`, so `src/main/A.java` is not one.
var antigravityPath = regexp.MustCompile(`(?:file://|^|[\s"'=(])(/[^\s"'<>()\x60\\]+)`)

// antigravityInFolder tells whether a transcript's tool arguments and the learner's active document point mostly
// inside dirs: at least one path, and more inside than outside (temporary folders and Antigravity's own not counted).
func antigravityInFolder(raw []byte, dirs []string) bool {
	inside, outside := 0, 0
	count := func(s string) {
		for _, m := range antigravityPath.FindAllStringSubmatch(s, -1) {
			p := m[1]
			switch {
			case insideAny(p, dirs):
				inside++
			case strings.HasPrefix(p, "/tmp/"), strings.HasPrefix(p, "/private/"), strings.HasPrefix(p, "/var/"),
				strings.HasPrefix(p, "/dev/"), strings.HasPrefix(p, "/usr/"), strings.HasPrefix(p, "/opt/"),
				strings.Contains(p, "/.gemini/"), !strings.Contains(p[1:], "/"):
			default:
				outside++
			}
		}
	}
	for _, s := range antigravitySteps(raw) {
		for _, c := range s.ToolCalls {
			count(string(c.Args))
		}
		if s.Type == "USER_INPUT" {
			if m := antigravityActiveDoc.FindStringSubmatch(s.Content); m != nil {
				count(m[1])
			}
		}
	}
	return inside > 0 && inside > outside
}

type antigravityStep struct {
	StepIndex int    `json:"step_index"`
	Source    string `json:"source"` // USER_EXPLICIT | MODEL | SYSTEM
	Type      string `json:"type"`   // USER_INPUT | PLANNER_RESPONSE | GENERIC (a tool's result) | SYSTEM_MESSAGE | ERROR_MESSAGE
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
	Content   string `json:"content"`
	Error     string `json:"error"`
	ToolCalls []struct {
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
	} `json:"tool_calls"`
}

func antigravitySteps(raw []byte) []antigravityStep {
	var steps []antigravityStep
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		var s antigravityStep
		if json.Unmarshal(sc.Bytes(), &s) == nil && s.Type != "" {
			steps = append(steps, s)
		}
	}
	return steps
}

var (
	antigravityRequest   = regexp.MustCompile(`(?s)<USER_REQUEST>\n?(.*?)\n?</USER_REQUEST>`)
	antigravityActiveDoc = regexp.MustCompile(`Active Document: (\S+)`)
	antigravityStamp     = regexp.MustCompile(`(?m)^(?:Created|Completed) At: \S+\n`)
	antigravityExit      = regexp.MustCompile(`Command exited with code (-?\d+)`)
)

func antigravityArg(args json.RawMessage, keys ...string) string {
	var m map[string]json.RawMessage
	if json.Unmarshal(args, &m) != nil {
		return ""
	}
	for _, k := range keys {
		var s string
		if raw, ok := m[k]; ok && json.Unmarshal(raw, &s) == nil && s != "" {
			return s
		}
	}
	return ""
}

// AntigravityEvents converts an Antigravity transcript (transcript_full.jsonl) into transcript events: the learner's
// requests (only the text inside <USER_REQUEST>, not the active document, local time or settings Antigravity adds),
// the model's replies and tool calls (commands, with the files a command writes as a file edit; file reads and edits;
// `update_steps` as plans; other tools by name), and the tool results that follow them in order, with exit codes.
// The model's thinking, token counts, system messages and API errors (capacity retries) are left out, as are steps
// before since.
func AntigravityEvents(session string, raw []byte, missionDir string, since time.Time, version string) []TranscriptEvent {
	var out []TranscriptEvent
	var pending []string // tools called and not yet answered, in order
	started := false
	for _, s := range antigravitySteps(raw) {
		t, err := time.Parse(time.RFC3339Nano, s.CreatedAt)
		if err != nil || (!since.IsZero() && t.Before(since)) {
			continue
		}
		ts := t.UTC().Format("2006-01-02T15:04:05.000Z")
		ev := func(actor, kind string) TranscriptEvent {
			return TranscriptEvent{TS: ts, Session: session, Actor: actor, Kind: kind}
		}
		if !started {
			start := ev("agent", "session_start")
			start.AgentVersion, start.Text = version, "session started"
			out = append(out, start)
			started = true
		}
		switch s.Type {
		case "USER_INPUT":
			text := s.Content
			if m := antigravityRequest.FindStringSubmatch(s.Content); m != nil {
				text = m[1]
			} else if i := strings.Index(text, "<ADDITIONAL_METADATA>"); i >= 0 {
				text = text[:i]
			}
			if strings.TrimSpace(text) != "" {
				p := ev("human", "user_prompt")
				p.Text = strings.TrimSpace(text)
				out = append(out, p)
			}
		case "PLANNER_RESPONSE":
			if strings.TrimSpace(s.Content) != "" {
				m := ev("agent", "agent_message")
				m.Text = s.Content
				out = append(out, m)
			}
			for _, c := range s.ToolCalls {
				out = append(out, antigravityTool(c.Name, c.Args, ev, missionDir)...)
				pending = append(pending, c.Name)
			}
		case "GENERIC":
			r := ev("tool", "tool_result")
			if len(pending) > 0 {
				r.Tool, pending = pending[0], pending[1:]
			}
			r.Text = strings.TrimSpace(antigravityStamp.ReplaceAllString(s.Content, ""))
			if m := antigravityExit.FindStringSubmatch(r.Text); m != nil {
				if code, err := strconv.Atoi(m[1]); err == nil && code >= 0 {
					r.ExitCode = &code
				}
			}
			if s.Status == "ERROR" || s.Error != "" {
				if r.ExitCode == nil {
					one := 1
					r.ExitCode = &one
				}
				if r.Text == "" {
					r.Text = s.Error
				}
			}
			r.Text = cut(r.Text, maxToolOutput)
			if r.Text == "" {
				r.Text = r.Tool + " done"
			}
			out = append(out, r)
		}
	}
	return out
}

func antigravityTool(name string, args json.RawMessage, ev func(actor, kind string) TranscriptEvent, missionDir string) []TranscriptEvent {
	call := ev("agent", "tool_call")
	call.Tool = name
	path := relativeTo(antigravityArg(args, "Path", "AbsolutePath", "TargetFile", "File", "path"), missionDir)
	switch name {
	case "run_command":
		cmd := antigravityArg(args, "CommandLine", "Command", "command")
		call.Kind, call.Command, call.Text = "command", cmd, name+": "+cmd
		out := []TranscriptEvent{call}
		workdir := antigravityArg(args, "Cwd", "cwd")
		if files := ShellEditedFiles(cmd, workdir, missionDir); len(files) > 0 {
			edit := ev("agent", "file_edit")
			edit.Tool, edit.Files, edit.Text = name, files, "edit "+strings.Join(files, ", ")
			out = append(out, edit)
		}
		return out
	case "read_file", "view_file", "view_file_outline", "view_code_item":
		call.Kind, call.Text = "file_read", "read "+path
	case "write_file", "edit_file", "replace_file_content", "multi_replace_file_content", "write_to_file":
		call.Kind, call.Text = "file_edit", "edit "+path
	case "update_steps":
		var a struct {
			Steps []struct {
				Status string `json:"status"`
				Title  string `json:"title"`
			} `json:"steps"`
		}
		_ = json.Unmarshal(args, &a)
		var lines []string
		for _, st := range a.Steps {
			lines = append(lines, "["+st.Status+"] "+st.Title)
		}
		call.Kind, call.Text = "plan", strings.Join(lines, "\n")
		if call.Text == "" {
			call.Text = "plan cleared"
		}
		return []TranscriptEvent{call}
	default:
		call.Text = "tool " + name
		return []TranscriptEvent{call}
	}
	if path != "" {
		call.Files = []string{path}
	}
	return []TranscriptEvent{call}
}
