package redact

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// openCodeRun runs the OpenCode CLI in dir and returns its standard output (replaced in tests). OpenCode (2.x) keeps
// sessions in a SQLite database; `opencode session list` / `session export` read them without the CLI opening it.
var openCodeRun = func(dir string, timeout time.Duration, args ...string) ([]byte, error) {
	bin, err := exec.LookPath("opencode")
	if err != nil {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return nil, err
		}
		bin = filepath.Join(home, ".opencode", "bin", "opencode") // the installer's folder, often not on PATH
		if _, serr := os.Stat(bin); serr != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	return cmd.Output()
}

var openCodeVersionRe = regexp.MustCompile(`\d+\.\d+\.\d+\S*`)

// OpenCodeTranscripts converts this mission folder's OpenCode sessions active since the session's start into the
// shared format and writes each to <missionDir>/.aisdlc/agent-sessions/opencode-<id>.jsonl (git-ignored, 0600), so it
// goes through the same redaction preview and consent as every other transcript. It returns the files written; none
// when OpenCode is not installed or has no session here.
func OpenCodeTranscripts(missionDir string, since time.Time) []string {
	listed, err := openCodeRun(missionDir, 30*time.Second, "session", "list", "--format", "json", "-n", "50")
	if err != nil {
		return nil
	}
	var sessions []struct {
		ID        string `json:"id"`
		Directory string `json:"directory"`
		Updated   int64  `json:"updated"`
	}
	if json.Unmarshal(listed, &sessions) != nil {
		return nil
	}
	dirs := []string{filepath.Clean(missionDir)}
	if real, err := filepath.EvalSymlinks(missionDir); err == nil && real != dirs[0] {
		dirs = append(dirs, real)
	}
	version := ""
	if out, err := openCodeRun(missionDir, 10*time.Second, "--version"); err == nil {
		version = openCodeVersionRe.FindString(string(out))
	}

	outDir := filepath.Join(missionDir, ".aisdlc", "agent-sessions")
	var written []string
	for _, s := range sessions {
		if s.ID == "" || !insideAny(s.Directory, dirs) || (!since.IsZero() && time.UnixMilli(s.Updated).Before(since)) {
			continue
		}
		exported, err := openCodeRun(missionDir, 60*time.Second, "session", "export", s.ID)
		if err != nil {
			continue
		}
		events, err := OpenCodeEvents(exported, dirs[0], since, version)
		if err != nil || len(events) == 0 {
			continue
		}
		if err := os.MkdirAll(outDir, 0o700); err != nil {
			return written
		}
		path := filepath.Join(outDir, "opencode-"+nonAlnum.ReplaceAllString(s.ID, "_")+".jsonl")
		if os.WriteFile(path, []byte(MarshalEvents(events)), 0o600) == nil {
			written = append(written, path)
		}
	}
	sort.Strings(written)
	return written
}

type openCodeExport struct {
	Info struct {
		ID   string `json:"id"`
		Time struct {
			Created int64 `json:"created"`
		} `json:"time"`
	} `json:"info"`
	Messages []struct {
		Type string `json:"type"` // user | assistant | synthetic | idle
		Time struct {
			Created int64 `json:"created"`
		} `json:"time"`
		Text     string `json:"text"`
		Metadata struct {
			Exit *int `json:"exit"`
		} `json:"metadata"`
		Content []openCodePart `json:"content"`
	} `json:"messages"`
}

type openCodePart struct {
	Type  string `json:"type"` // text | reasoning | tool
	Text  string `json:"text"`
	Name  string `json:"name"`
	State struct {
		Status   string                     `json:"status"`
		Input    map[string]json.RawMessage `json:"input"`
		Content  json.RawMessage            `json:"content"`
		Error    string                     `json:"error"`
		Metadata struct {
			Exit *int `json:"exit"`
		} `json:"metadata"`
	} `json:"state"`
}

func (p openCodePart) input(keys ...string) string {
	for _, k := range keys {
		var s string
		if raw, ok := p.State.Input[k]; ok && json.Unmarshal(raw, &s) == nil && s != "" {
			return s
		}
	}
	return ""
}

func (p openCodePart) output() string {
	var blocks []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(p.State.Content, &blocks) == nil {
		var texts []string
		for _, b := range blocks {
			if b.Text != "" {
				texts = append(texts, b.Text)
			}
		}
		return strings.Join(texts, "\n")
	}
	var s string
	if json.Unmarshal(p.State.Content, &s) == nil {
		return s
	}
	return ""
}

// OpenCodeEvents converts an `opencode session export` document into transcript events: the learner's prompts, the
// agent's replies, its tool calls (shell commands, with the files a command writes as a file edit; reads; writes,
// edits and patches; other tools by name) and their results with exit codes. The agent's reasoning, idle markers and
// token counts are left out, as are messages before since.
func OpenCodeEvents(raw []byte, missionDir string, since time.Time, version string) ([]TranscriptEvent, error) {
	var doc openCodeExport
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("read OpenCode export: %w", err)
	}
	if doc.Info.ID == "" {
		return nil, fmt.Errorf("read OpenCode export: no session id")
	}
	session := doc.Info.ID
	var events []TranscriptEvent
	keep := func(ms int64) bool { return since.IsZero() || !time.UnixMilli(ms).Before(since) }
	if keep(doc.Info.Time.Created) {
		events = append(events, TranscriptEvent{TS: eventTime(doc.Info.Time.Created), Session: session,
			AgentVersion: version, Actor: "agent", Kind: "session_start", Text: "session started"})
	}
	for _, m := range doc.Messages {
		if !keep(m.Time.Created) {
			continue
		}
		ts := eventTime(m.Time.Created)
		ev := func(actor, kind string) TranscriptEvent {
			return TranscriptEvent{TS: ts, Session: session, Actor: actor, Kind: kind}
		}
		switch m.Type {
		case "user":
			if strings.TrimSpace(m.Text) != "" {
				e := ev("human", "user_prompt")
				e.Text = m.Text
				events = append(events, e)
			}
		case "synthetic": // a background command's result, delivered to the agent as a message
			e := ev("tool", "tool_result")
			e.Text = cut(m.Text, maxToolOutput)
			e.ExitCode = m.Metadata.Exit
			events = append(events, e)
		case "assistant":
			for _, p := range m.Content {
				switch p.Type {
				case "text":
					if strings.TrimSpace(p.Text) != "" {
						e := ev("agent", "agent_message")
						e.Text = p.Text
						events = append(events, e)
					}
				case "tool":
					events = append(events, openCodeTool(p, ev, missionDir)...)
				}
			}
		}
	}
	return events, nil
}

func openCodeTool(p openCodePart, ev func(actor, kind string) TranscriptEvent, missionDir string) []TranscriptEvent {
	var out []TranscriptEvent
	call := ev("agent", "tool_call")
	call.Tool = p.Name
	switch p.Name {
	case "shell", "bash":
		cmd := p.input("command")
		call.Kind, call.Command, call.Text = "command", cmd, p.Name+": "+cmd
		out = append(out, call)
		workdir := p.input("workdir", "cwd")
		if files := ShellEditedFiles(cmd, workdir, missionDir); len(files) > 0 {
			edit := ev("agent", "file_edit")
			edit.Tool, edit.Files, edit.Text = p.Name, files, "edit "+strings.Join(files, ", ")
			out = append(out, edit)
		}
	case "read", "view":
		call.Kind = "file_read"
		if f := p.input("path", "filePath", "file_path"); f != "" {
			f = relativeTo(f, missionDir)
			call.Files, call.Text = []string{f}, "read "+f
		}
		out = append(out, call)
	case "write", "edit", "multiedit", "create":
		call.Kind = "file_edit"
		if f := p.input("path", "filePath", "file_path"); f != "" {
			f = relativeTo(f, missionDir)
			call.Files, call.Text = []string{f}, "edit "+f
		}
		out = append(out, call)
	case "patch", "apply_patch":
		call.Kind = "file_edit"
		var files []string
		for _, m := range patchFile.FindAllStringSubmatch(p.input("patchText", "patch", "input"), -1) {
			files = append(files, relativeTo(strings.TrimSpace(m[1]+m[2]), missionDir))
		}
		call.Files, call.Text = files, "edit "+strings.Join(files, ", ")
		out = append(out, call)
	default:
		call.Text = "tool " + p.Name
		out = append(out, call)
	}

	if p.State.Status == "" || p.State.Status == "pending" || p.State.Status == "running" {
		return out
	}
	result := ev("tool", "tool_result")
	result.Tool = p.Name
	result.Text = cut(p.output(), maxToolOutput)
	result.ExitCode = p.State.Metadata.Exit
	if p.State.Status == "error" {
		if result.Text == "" {
			result.Text = cut(p.State.Error, maxToolOutput)
		}
		if result.ExitCode == nil {
			one := 1
			result.ExitCode = &one
		}
	}
	if result.Text == "" {
		result.Text = p.Name + " " + p.State.Status
	}
	return append(out, result)
}
