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

// piAgentDir is the pi coding agent's folder: $PI_CODING_AGENT_DIR when set, else ~/.pi/agent.
func piAgentDir() string {
	if d := os.Getenv("PI_CODING_AGENT_DIR"); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".pi", "agent")
}

// PiTranscripts converts this mission folder's pi sessions with entries since the session's start into the shared
// format, written to <missionDir>/.aisdlc/agent-sessions/pi-<id>.jsonl (git-ignored, 0600) for the usual preview and
// consent. pi (1.6) keeps each session as one JSONL file under <agent dir>/sessions/<folder>/: a `session` header with
// its `cwd`, then entries. A session is this folder's when its header's cwd is the folder or inside it; files of other
// folders are read no further than that first line. pi's auth.json is never read.
func PiTranscripts(missionDir string, since time.Time) []string {
	agentDir := piAgentDir()
	if agentDir == "" {
		return nil
	}
	dirs := []string{filepath.Clean(missionDir)}
	if real, err := filepath.EvalSymlinks(missionDir); err == nil && real != dirs[0] {
		dirs = append(dirs, real)
	}
	files, _ := filepath.Glob(filepath.Join(agentDir, "sessions", "*", "*.jsonl"))
	outDir := filepath.Join(missionDir, ".aisdlc", "agent-sessions")
	var written []string
	for _, f := range files {
		id, cwd := piHeader(f)
		if id == "" || !insideAny(cwd, dirs) {
			continue
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		events := PiEvents(raw, dirs[0], since)
		if len(events) == 0 {
			continue
		}
		if err := os.MkdirAll(outDir, 0o700); err != nil {
			return written
		}
		path := filepath.Join(outDir, "pi-"+nonAlnum.ReplaceAllString(id, "_")+".jsonl")
		if os.WriteFile(path, []byte(MarshalEvents(events)), 0o600) == nil {
			written = append(written, path)
		}
	}
	sort.Strings(written)
	return written
}

// piHeader reads a session file's first line: its id and working folder.
func piHeader(path string) (string, string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	r := bufio.NewReader(f)
	line, _ := r.ReadBytes('\n')
	var h struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Cwd  string `json:"cwd"`
	}
	if json.Unmarshal(line, &h) != nil || h.Type != "session" {
		return "", ""
	}
	return h.ID, h.Cwd
}

type piContent []struct {
	Type      string                     `json:"type"` // text | thinking | toolCall | image
	Text      string                     `json:"text"`
	ID        string                     `json:"id"`
	Name      string                     `json:"name"`
	Arguments map[string]json.RawMessage `json:"arguments"`
}

func (c piContent) text() string {
	var texts []string
	for _, b := range c {
		if b.Type == "text" && b.Text != "" {
			texts = append(texts, b.Text)
		}
	}
	return strings.Join(texts, "\n")
}

type piEntry struct {
	Type      string `json:"type"` // session | message | model_change | thinking_level_change | compaction | …
	ID        string `json:"id"`
	Timestamp string `json:"timestamp"`
	Cwd       string `json:"cwd"`
	Message   *struct {
		Role     string          `json:"role"` // user | assistant | toolResult | bashExecution | system | custom
		Content  json.RawMessage `json:"content"`
		ToolName string          `json:"toolName"`
		IsError  bool            `json:"isError"`
		Command  string          `json:"command"`  // bashExecution: a command the learner ran with !
		Output   string          `json:"output"`   // bashExecution
		ExitCode *int            `json:"exitCode"` // bashExecution
	} `json:"message"`
}

func (e piEntry) content() piContent {
	var c piContent
	if e.Message == nil {
		return nil
	}
	if json.Unmarshal(e.Message.Content, &c) == nil {
		return c
	}
	var s string
	if json.Unmarshal(e.Message.Content, &s) == nil && s != "" {
		return piContent{{Type: "text", Text: s}}
	}
	return nil
}

var piExit = regexp.MustCompile(`Command exited with code (-?\d+)\s*$`)

// PiEvents converts a pi session file into transcript events: the learner's prompts and `!` commands, the agent's
// replies and tool calls (bash, with the files a command writes as a file edit; read; edit and write; other tools by
// name) and their results with exit codes. Every entry of the file goes up in order, a branch the learner left
// included. The system prompt, thinking, model and thinking-level changes, compaction and branch summaries, extension
// messages and token costs are left out, as are entries before since.
func PiEvents(raw []byte, missionDir string, since time.Time) []TranscriptEvent {
	var out []TranscriptEvent
	session := ""
	started := false
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		var e piEntry
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		if e.Type == "session" {
			session = e.ID
		}
		t, err := time.Parse(time.RFC3339Nano, e.Timestamp)
		if err != nil || (!since.IsZero() && t.Before(since)) || session == "" {
			continue
		}
		ts := t.UTC().Format("2006-01-02T15:04:05.000Z")
		ev := func(actor, kind string) TranscriptEvent {
			return TranscriptEvent{TS: ts, Session: session, Actor: actor, Kind: kind}
		}
		if !started {
			start := ev("agent", "session_start")
			start.Text = "session started"
			out = append(out, start)
			started = true
		}
		if e.Type != "message" || e.Message == nil {
			continue
		}
		switch e.Message.Role {
		case "user":
			if text := e.content().text(); strings.TrimSpace(text) != "" {
				p := ev("human", "user_prompt")
				p.Text = text
				out = append(out, p)
			}
		case "bashExecution":
			c := ev("human", "command")
			c.Tool, c.Command, c.Text = "bash", e.Message.Command, "! "+e.Message.Command
			r := ev("tool", "tool_result")
			r.Tool, r.Text, r.ExitCode = "bash", cut(e.Message.Output, maxToolOutput), e.Message.ExitCode
			if r.Text == "" {
				r.Text = "bash done"
			}
			out = append(out, c, r)
		case "assistant":
			for _, b := range e.content() {
				switch b.Type {
				case "text":
					if strings.TrimSpace(b.Text) != "" {
						m := ev("agent", "agent_message")
						m.Text = b.Text
						out = append(out, m)
					}
				case "toolCall":
					out = append(out, piTool(b.Name, b.Arguments, ev, missionDir)...)
				}
			}
		case "toolResult":
			r := ev("tool", "tool_result")
			r.Tool = e.Message.ToolName
			r.Text = strings.TrimSpace(e.content().text())
			if m := piExit.FindStringSubmatch(r.Text); m != nil {
				if code, err := strconv.Atoi(m[1]); err == nil && code >= 0 {
					r.ExitCode = &code
				}
			}
			if r.ExitCode == nil && r.Tool == "bash" && !e.Message.IsError {
				zero := 0 // pi notes the exit code only when a command fails
				r.ExitCode = &zero
			}
			if e.Message.IsError && r.ExitCode == nil {
				one := 1
				r.ExitCode = &one
			}
			if len(r.Text) > maxToolOutput { // keep the end: that is where the exit code and the failure are
				r.Text = r.Text[len(r.Text)-maxToolOutput:]
				for len(r.Text) > 0 && !utf8Start(r.Text[0]) {
					r.Text = r.Text[1:]
				}
			}
			if r.Text == "" {
				r.Text = r.Tool + " done"
			}
			out = append(out, r)
		}
	}
	return out
}

// utf8Start tells whether b can start a UTF-8 character (not a continuation byte).
func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

func piTool(name string, args map[string]json.RawMessage, ev func(actor, kind string) TranscriptEvent, missionDir string) []TranscriptEvent {
	arg := func(k string) string {
		var s string
		if raw, ok := args[k]; ok && json.Unmarshal(raw, &s) == nil {
			return s
		}
		return ""
	}
	call := ev("agent", "tool_call")
	call.Tool = name
	switch name {
	case "bash":
		cmd := arg("command")
		call.Kind, call.Command, call.Text = "command", cmd, "bash: "+cmd
		out := []TranscriptEvent{call}
		if files := ShellEditedFiles(cmd, "", missionDir); len(files) > 0 {
			edit := ev("agent", "file_edit")
			edit.Tool, edit.Files, edit.Text = name, files, "edit "+strings.Join(files, ", ")
			out = append(out, edit)
		}
		return out
	case "read", "edit", "write":
		f := relativeTo(arg("path"), missionDir)
		call.Kind, call.Text = "file_edit", "edit "+f
		if name == "read" {
			call.Kind, call.Text = "file_read", "read "+f
		}
		if f != "" {
			call.Files = []string{f}
		}
		return []TranscriptEvent{call}
	}
	call.Text = "tool " + name
	return []TranscriptEvent{call}
}
