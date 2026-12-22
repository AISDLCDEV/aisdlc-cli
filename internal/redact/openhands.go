package redact

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// openHandsHome is OpenHands' folder: $OPENHANDS_HOME when set, else ~/.openhands.
func openHandsHome() string {
	if h := os.Getenv("OPENHANDS_HOME"); h != "" {
		return h
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".openhands")
}

// openHandsConversationDirs are where OpenHands' Agent Canvas keeps one folder per conversation:
// `agent-canvas/dev_conversations` (seen in a real run), `agent-canvas/conversations` in case a release drops the
// prefix. The OpenHands CLI is no longer maintained (OpenHands recommends the Agent Canvas), so its folder is not read.
var openHandsConversationDirs = []string{
	filepath.Join("agent-canvas", "dev_conversations"),
	filepath.Join("agent-canvas", "conversations"),
}

// OpenHandsTranscripts converts this mission folder's OpenHands conversations active since the session's start into
// the shared format, written to <missionDir>/.aisdlc/agent-sessions/openhands-<id>.jsonl (git-ignored, 0600) for the
// usual preview and consent. A conversation folder holds base_state.json (its workspace) and events/event-NNNNN-*.json,
// one event per file. Only the workspace's folder is read from base_state.json (it and meta.json also hold secret
// settings, which never go up); conversations of other folders are not read further.
func OpenHandsTranscripts(missionDir string, since time.Time) []string {
	home := openHandsHome()
	if home == "" {
		return nil
	}
	dirs := []string{filepath.Clean(missionDir)}
	if real, err := filepath.EvalSymlinks(missionDir); err == nil && real != dirs[0] {
		dirs = append(dirs, real)
	}
	var convs []string
	for _, d := range openHandsConversationDirs {
		matches, _ := filepath.Glob(filepath.Join(home, d, "*", "base_state.json"))
		convs = append(convs, matches...)
	}

	outDir := filepath.Join(missionDir, ".aisdlc", "agent-sessions")
	var written []string
	for _, state := range convs {
		raw, err := os.ReadFile(state)
		if err != nil {
			continue
		}
		var s struct {
			Workspace struct {
				WorkingDir string `json:"working_dir"`
			} `json:"workspace"`
		}
		if json.Unmarshal(raw, &s) != nil || s.Workspace.WorkingDir == "" || !insideAny(s.Workspace.WorkingDir, dirs) {
			continue
		}
		conv := filepath.Dir(state)
		files, _ := filepath.Glob(filepath.Join(conv, "events", "event-*.json"))
		sort.Strings(files) // event-NNNNN-<uuid>.json: the number orders them
		var evs [][]byte
		for _, f := range files {
			if b, err := os.ReadFile(f); err == nil {
				evs = append(evs, b)
			}
		}
		id := filepath.Base(conv)
		events := OpenHandsEvents(id, evs, dirs[0], since, "")
		if len(events) == 0 {
			continue
		}
		if err := os.MkdirAll(outDir, 0o700); err != nil {
			return written
		}
		path := filepath.Join(outDir, "openhands-"+nonAlnum.ReplaceAllString(id, "_")+".jsonl")
		if os.WriteFile(path, []byte(MarshalEvents(events)), 0o600) == nil {
			written = append(written, path)
		}
	}
	sort.Strings(written)
	return written
}

type openHandsContent []struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func (c openHandsContent) text() string {
	var texts []string
	for _, b := range c {
		if b.Type == "text" && b.Text != "" {
			texts = append(texts, b.Text)
		}
	}
	return strings.Join(texts, "\n")
}

type openHandsEvent struct {
	Timestamp  string `json:"timestamp"`
	Source     string `json:"source"` // user | agent | environment
	Kind       string `json:"kind"`
	ToolName   string `json:"tool_name"`
	LLMMessage *struct {
		Content openHandsContent `json:"content"`
	} `json:"llm_message"`
	Action      map[string]json.RawMessage `json:"action"`
	Observation *struct {
		Kind     string           `json:"kind"`
		Content  openHandsContent `json:"content"`
		IsError  bool             `json:"is_error"`
		ExitCode *int             `json:"exit_code"`
	} `json:"observation"`
	Error string `json:"error"` // AgentErrorEvent
}

func (e openHandsEvent) action(key string) string {
	var s string
	if raw, ok := e.Action[key]; ok && json.Unmarshal(raw, &s) == nil {
		return s
	}
	return ""
}

// openHandsTime reads an event's timestamp. OpenHands writes local time without a zone (2026-11-24T19:13:05.302444 on
// a machine at +05:30 for 13:43:05Z), so a time without one is taken as this machine's local time.
func openHandsTime(ts string) (time.Time, bool) {
	if t, err := time.Parse(time.RFC3339Nano, ts); err == nil {
		return t, true
	}
	if t, err := time.ParseInLocation("2006-01-02T15:04:05.999999999", ts, time.Local); err == nil {
		return t, true
	}
	return time.Time{}, false
}

// OpenHandsEvents converts one OpenHands conversation's event files (in order) into transcript events: the learner's
// prompts, the agent's replies, its actions (terminal commands, with the files a command writes as a file edit; the
// file editor's views and edits; task-list plans; other tools by name) and their observations as results with exit
// codes. The agent's thoughts and reasoning, the system prompt, state updates, security analyses, condensations and
// the terminal's user and host names are left out, as are events before since.
func OpenHandsEvents(session string, raw [][]byte, missionDir string, since time.Time, version string) []TranscriptEvent {
	var out []TranscriptEvent
	started := false
	for _, b := range raw {
		var e openHandsEvent
		if json.Unmarshal(b, &e) != nil {
			continue
		}
		t, ok := openHandsTime(e.Timestamp)
		if !ok || (!since.IsZero() && t.Before(since)) {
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
		switch e.Kind {
		case "MessageEvent":
			if e.LLMMessage == nil {
				continue
			}
			text := e.LLMMessage.Content.text()
			if strings.TrimSpace(text) == "" {
				continue
			}
			if e.Source == "user" {
				m := ev("human", "user_prompt")
				m.Text = text
				out = append(out, m)
			} else if e.Source == "agent" {
				m := ev("agent", "agent_message")
				m.Text = text
				out = append(out, m)
			}
		case "ActionEvent":
			out = append(out, openHandsAction(e, ev, missionDir)...)
		case "ObservationEvent", "UserRejectObservation":
			if e.Observation == nil {
				continue
			}
			r := ev("tool", "tool_result")
			r.Tool = e.ToolName
			r.Text = cut(e.Observation.Content.text(), maxToolOutput)
			if c := e.Observation.ExitCode; c != nil && *c >= 0 { // -1: still running or unknown
				r.ExitCode = c
			}
			if (e.Observation.IsError || e.Kind == "UserRejectObservation") && r.ExitCode == nil {
				one := 1
				r.ExitCode = &one
			}
			if r.Text == "" {
				r.Text = e.ToolName + " done"
			}
			out = append(out, r)
		case "AgentErrorEvent":
			r := ev("tool", "tool_result")
			one := 1
			r.Tool, r.Text, r.ExitCode = e.ToolName, cut(e.Error, maxToolOutput), &one
			out = append(out, r)
		}
	}
	return out
}

func openHandsAction(e openHandsEvent, ev func(actor, kind string) TranscriptEvent, missionDir string) []TranscriptEvent {
	var kind string
	if raw, ok := e.Action["kind"]; ok {
		_ = json.Unmarshal(raw, &kind)
	}
	call := ev("agent", "tool_call")
	call.Tool = e.ToolName
	if call.Tool == "" {
		call.Tool = kind
	}
	switch kind {
	case "TerminalAction", "CmdRunAction", "ExecuteBashAction":
		cmd := e.action("command")
		if e.Action["is_input"] != nil && string(e.Action["is_input"]) == "true" {
			call.Text = "terminal input: " + cmd // keys sent to a running command, not a new command
			return []TranscriptEvent{call}
		}
		call.Kind, call.Command, call.Text = "command", cmd, call.Tool+": "+cmd
		out := []TranscriptEvent{call}
		if files := ShellEditedFiles(cmd, "", missionDir); len(files) > 0 {
			edit := ev("agent", "file_edit")
			edit.Tool, edit.Files, edit.Text = call.Tool, files, "edit "+strings.Join(files, ", ")
			out = append(out, edit)
		}
		return out
	case "FileEditorAction", "StrReplaceEditorAction", "FileReadAction", "FileWriteAction", "FileEditAction":
		f := relativeTo(e.action("path"), missionDir)
		switch cmd := e.action("command"); {
		case cmd == "view" || kind == "FileReadAction":
			call.Kind = "file_read"
			call.Text = "read " + f
		default: // create, str_replace, insert, undo_edit
			call.Kind = "file_edit"
			call.Text = "edit " + f
		}
		if f != "" {
			call.Files = []string{f}
		}
		return []TranscriptEvent{call}
	case "TaskTrackerAction":
		if e.action("command") != "plan" {
			call.Text = "tool " + call.Tool
			return []TranscriptEvent{call}
		}
		var tasks []struct {
			Title  string `json:"title"`
			Notes  string `json:"notes"`
			Status string `json:"status"`
		}
		_ = json.Unmarshal(e.Action["task_list"], &tasks)
		var lines []string
		for _, t := range tasks {
			line := "[" + t.Status + "] " + t.Title
			if t.Notes != "" {
				line += ": " + t.Notes
			}
			lines = append(lines, line)
		}
		call.Kind, call.Text = "plan", strings.Join(lines, "\n")
		if call.Text == "" {
			call.Text = "plan cleared"
		}
		return []TranscriptEvent{call}
	}
	call.Text = "tool " + call.Tool
	return []TranscriptEvent{call}
}
