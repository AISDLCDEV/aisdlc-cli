package redact

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// geminiHome is Gemini CLI's folder: $GEMINI_CLI_HOME/.gemini when set, else ~/.gemini.
func geminiHome() string {
	if h := os.Getenv("GEMINI_CLI_HOME"); h != "" {
		return filepath.Join(h, ".gemini")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".gemini")
}

// geminiVersion asks the installed Gemini CLI for its version (replaced in tests).
var geminiVersion = func() string {
	bin, err := exec.LookPath("gemini")
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--version").Output()
	if err != nil {
		return ""
	}
	return openCodeVersionRe.FindString(string(out))
}

// GeminiTranscripts converts this mission folder's Gemini CLI chats written since the session's start into the shared
// format, written to <missionDir>/.aisdlc/agent-sessions/gemini-<id>.jsonl (git-ignored, 0600) for the usual preview
// and consent. Gemini CLI keeps a project's chats in <home>/tmp/<project>/chats/: <project> is a short name whose
// `.project_root` file holds the folder (0.70), or the folder's SHA-256 (older releases). Chats are `session-*.jsonl`
// (0.70: a header line, then records, a changed record written again in full) or `session-*.json` (older: one document
// with a `messages` list). Chats of other folders are never read.
func GeminiTranscripts(missionDir string, since time.Time) []string {
	home := geminiHome()
	if home == "" {
		return nil
	}
	dirs := []string{filepath.Clean(missionDir)}
	if real, err := filepath.EvalSymlinks(missionDir); err == nil && real != dirs[0] {
		dirs = append(dirs, real)
	}
	projects := map[string]bool{}
	for _, d := range dirs {
		sum := sha256.Sum256([]byte(d))
		projects[filepath.Join(home, "tmp", hex.EncodeToString(sum[:]))] = true
	}
	roots, _ := filepath.Glob(filepath.Join(home, "tmp", "*", ".project_root"))
	for _, r := range roots {
		if b, err := os.ReadFile(r); err == nil {
			for _, d := range dirs {
				if filepath.Clean(strings.TrimSpace(string(b))) == d {
					projects[filepath.Dir(r)] = true
				}
			}
		}
	}

	var chats []string
	for p := range projects {
		for _, pattern := range []string{"session-*.jsonl", "session-*.json"} {
			matches, _ := filepath.Glob(filepath.Join(p, "chats", pattern))
			for _, m := range matches {
				if info, err := os.Stat(m); err == nil && !info.ModTime().Before(since) {
					chats = append(chats, m)
				}
			}
		}
	}
	if len(chats) == 0 {
		return nil
	}
	sort.Strings(chats)
	version := geminiVersion()
	outDir := filepath.Join(missionDir, ".aisdlc", "agent-sessions")
	var written []string
	for _, c := range chats {
		raw, err := os.ReadFile(c)
		if err != nil {
			continue
		}
		session, events := GeminiEvents(raw, dirs[0], since, version)
		if len(events) == 0 {
			continue
		}
		if err := os.MkdirAll(outDir, 0o700); err != nil {
			return written
		}
		path := filepath.Join(outDir, "gemini-"+nonAlnum.ReplaceAllString(session, "_")+".jsonl")
		if os.WriteFile(path, []byte(MarshalEvents(events)), 0o600) == nil {
			written = append(written, path)
		}
	}
	return written
}

type geminiRecord struct {
	ID        string          `json:"id"`
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"` // user | gemini | info | error | warning
	Content   json.RawMessage `json:"content"`
	ToolCalls []geminiCall    `json:"toolCalls"`
}

type geminiCall struct {
	Name   string                     `json:"name"`
	Args   map[string]json.RawMessage `json:"args"`
	Status string                     `json:"status"` // scheduled | executing | success | error | cancelled
	Result []struct {
		FunctionResponse struct {
			Response struct {
				Output string `json:"output"`
				Error  string `json:"error"`
			} `json:"response"`
		} `json:"functionResponse"`
	} `json:"result"`
}

func (c geminiCall) arg(keys ...string) string {
	for _, k := range keys {
		var s string
		if raw, ok := c.Args[k]; ok && json.Unmarshal(raw, &s) == nil && s != "" {
			return s
		}
	}
	return ""
}

func (c geminiCall) argList(key string) []string {
	var list []string
	if raw, ok := c.Args[key]; ok {
		_ = json.Unmarshal(raw, &list)
	}
	return list
}

// geminiText is a message's text: a string, or the `text` parts of a parts list (other parts, such as tool responses
// and the model's thought signatures, are not text).
func geminiText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Text    string `json:"text"`
		Thought bool   `json:"thought"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	var texts []string
	for _, p := range parts {
		if p.Text != "" && !p.Thought {
			texts = append(texts, p.Text)
		}
	}
	return strings.Join(texts, "\n")
}

var geminiExitRe = regexp.MustCompile(`(?m)^Exit Code: (-?\d+)`)

// GeminiEvents converts one Gemini CLI chat into transcript events and returns its session ID: the learner's prompts
// (Gemini's own `<session_context>` setup message left out), the model's replies, its tool calls (shell commands, with
// the files a command writes as a file edit; file reads; `replace` / `write_file` edits; `update_topic` and
// `write_todos` as plans; other tools by name) and their results with exit codes. The model's thoughts, token counts
// and Gemini's info messages (sign-in links among them) are left out, as are records before since. In a sub-agent's
// chat (header `kind` other than "main") the prompts are the main agent's, never the learner's.
func GeminiEvents(raw []byte, missionDir string, since time.Time, version string) (string, []TranscriptEvent) {
	var header struct {
		SessionID string         `json:"sessionId"`
		StartTime string         `json:"startTime"`
		Kind      string         `json:"kind"`
		Messages  []geminiRecord `json:"messages"`
	}
	var records []geminiRecord
	if json.Unmarshal(raw, &header) == nil && header.Messages != nil {
		records = header.Messages // an older single-document chat
	} else {
		header.SessionID, header.StartTime, header.Kind = "", "", ""
		byID := map[string]int{}
		sc := bufio.NewScanner(bytes.NewReader(raw))
		sc.Buffer(make([]byte, 1<<20), 64<<20)
		for sc.Scan() {
			line := sc.Bytes()
			var probe struct {
				SessionID string `json:"sessionId"`
				StartTime string `json:"startTime"`
				Kind      string `json:"kind"`
				ID        string `json:"id"`
			}
			if json.Unmarshal(line, &probe) != nil {
				continue
			}
			if probe.SessionID != "" && probe.ID == "" {
				header.SessionID, header.StartTime, header.Kind = probe.SessionID, probe.StartTime, probe.Kind
				continue
			}
			var r geminiRecord
			if probe.ID == "" || json.Unmarshal(line, &r) != nil {
				continue // `$set` / `$patch` bookkeeping
			}
			if i, ok := byID[r.ID]; ok {
				records[i] = r // written again when it changed: the last copy is the record
			} else {
				byID[r.ID] = len(records)
				records = append(records, r)
			}
		}
	}
	if header.SessionID == "" {
		return "", nil
	}
	session := header.SessionID
	humanPrompts := header.Kind == "" || header.Kind == "main"
	keep := func(ts string) (string, bool) {
		t, err := time.Parse(time.RFC3339Nano, ts)
		if err != nil {
			return "", false
		}
		return t.UTC().Format("2006-01-02T15:04:05.000Z"), since.IsZero() || !t.Before(since)
	}

	var events []TranscriptEvent
	if ts, ok := keep(header.StartTime); ok {
		events = append(events, TranscriptEvent{TS: ts, Session: session, AgentVersion: version, Actor: "agent",
			Kind: "session_start", Text: "session started"})
	}
	for _, r := range records {
		ts, ok := keep(r.Timestamp)
		if !ok {
			continue
		}
		ev := func(actor, kind string) TranscriptEvent {
			return TranscriptEvent{TS: ts, Session: session, Actor: actor, Kind: kind}
		}
		switch r.Type {
		case "user":
			text := geminiText(r.Content)
			if strings.TrimSpace(text) == "" || strings.HasPrefix(strings.TrimSpace(text), "<session_context>") {
				continue
			}
			e := ev("human", "user_prompt")
			if !humanPrompts {
				e = ev("agent", "agent_message")
			}
			e.Text = text
			events = append(events, e)
		case "gemini":
			if text := geminiText(r.Content); strings.TrimSpace(text) != "" {
				e := ev("agent", "agent_message")
				e.Text = text
				events = append(events, e)
			}
			for _, c := range r.ToolCalls {
				events = append(events, geminiTool(c, ev, missionDir)...)
			}
		case "error":
			e := ev("agent", "error")
			e.Text = cut(geminiText(r.Content), maxToolOutput)
			events = append(events, e)
		}
	}
	return session, events
}

func geminiTool(c geminiCall, ev func(actor, kind string) TranscriptEvent, missionDir string) []TranscriptEvent {
	var out []TranscriptEvent
	call := ev("agent", "tool_call")
	call.Tool = c.Name
	files := func(paths ...string) []string {
		var rel []string
		for _, p := range paths {
			if p != "" {
				rel = append(rel, relativeTo(p, missionDir))
			}
		}
		return rel
	}
	switch c.Name {
	case "run_shell_command":
		cmd := c.arg("command")
		call.Kind, call.Command, call.Text = "command", cmd, c.Name+": "+cmd
		out = append(out, call)
		workdir := c.arg("dir_path", "directory")
		if workdir != "" && !filepath.IsAbs(workdir) {
			workdir = filepath.Join(missionDir, workdir)
		}
		if edited := ShellEditedFiles(cmd, workdir, missionDir); len(edited) > 0 {
			edit := ev("agent", "file_edit")
			edit.Tool, edit.Files, edit.Text = c.Name, edited, "edit "+strings.Join(edited, ", ")
			out = append(out, edit)
		}
	case "read_file", "read_many_files":
		call.Kind = "file_read"
		call.Files = files(append([]string{c.arg("file_path", "absolute_path", "path")}, c.argList("paths")...)...)
		call.Text = "read " + strings.Join(call.Files, ", ")
		out = append(out, call)
	case "replace", "write_file", "edit", "smart_edit":
		call.Kind = "file_edit"
		call.Files = files(c.arg("file_path", "absolute_path", "path"))
		call.Text = "edit " + strings.Join(call.Files, ", ")
		out = append(out, call)
	case "update_topic", "write_todos":
		call.Kind = "plan"
		call.Text = strings.TrimSpace(c.arg("title", "topic") + "\n" + c.arg("summary", "strategic_intent"))
		if raw, ok := c.Args["todos"]; ok && call.Text == "" {
			call.Text = string(raw)
		}
		if call.Text == "" {
			call.Text = c.Name
		}
		out = append(out, call)
	default:
		call.Text = "tool " + c.Name
		out = append(out, call)
	}

	if c.Status != "success" && c.Status != "error" && c.Status != "cancelled" {
		return out // never finished
	}
	result := ev("tool", "tool_result")
	result.Tool = c.Name
	var text, errText string
	for _, r := range c.Result {
		text += r.FunctionResponse.Response.Output
		errText += r.FunctionResponse.Response.Error
	}
	if text == "" {
		text = errText
	}
	result.Text = cut(strings.TrimSpace(text), maxToolOutput)
	if result.Text == "" {
		result.Text = c.Name + " " + c.Status
	}
	exit := 0
	switch {
	case geminiExitRe.MatchString(text):
		// Gemini CLI prints "Exit Code: N" for a command that failed, nothing for one that succeeded
		_ = json.Unmarshal([]byte(geminiExitRe.FindStringSubmatch(text)[1]), &exit)
		result.ExitCode = &exit
	case c.Status == "error" || errText != "":
		exit = 1
		result.ExitCode = &exit
	case c.Name == "run_shell_command" && c.Status == "success":
		result.ExitCode = &exit
	}
	return append(out, result)
}
