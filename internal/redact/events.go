package redact

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// EventsFormat is the shared transcript format (aisdlc-schemas runtime/transcript-event 0.1, one event per line) the
// CLI writes for agents the evaluator has no parser of its own for: OpenCode, Gemini CLI, OpenHands, Antigravity and pi.
const EventsFormat = "aisdlc-events-jsonl"

// TranscriptEvent is one line of EventsFormat. The CLI decides the kind; the evaluator only checks, redacts and cites.
type TranscriptEvent struct {
	SchemaVersion string   `json:"schema_version"`
	TS            string   `json:"ts"`
	Session       string   `json:"session"`
	AgentVersion  string   `json:"agent_version,omitempty"`
	Actor         string   `json:"actor"` // human | agent | tool
	Kind          string   `json:"kind"`  // session_start, user_prompt, agent_message, tool_call, tool_result, file_read, file_edit, command, …
	Text          string   `json:"text,omitempty"`
	Tool          string   `json:"tool,omitempty"`
	Files         []string `json:"files,omitempty"`
	Command       string   `json:"command,omitempty"`
	ExitCode      *int     `json:"exit_code,omitempty"`
}

// The schema's limits; longer values are cut so that no line is rejected.
const (
	maxEventText    = 16000
	maxEventCommand = 4000
	maxEventFiles   = 200
	maxEventPath    = 500
	maxEventShort   = 64
	maxEventTool    = 100
	maxEventSession = 200
	// Tool output is evidence of a result, not the result itself: the evaluator keeps 500 characters of it.
	maxToolOutput = 2000
)

// cut shortens s to at most n bytes without splitting a UTF-8 character.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// MarshalEvents writes events as EventsFormat, cutting each field to the schema's limits.
func MarshalEvents(events []TranscriptEvent) string {
	var b strings.Builder
	for _, e := range events {
		e.SchemaVersion = "0.1"
		e.Session = cut(e.Session, maxEventSession)
		e.AgentVersion = cut(e.AgentVersion, maxEventShort)
		e.Text = cut(e.Text, maxEventText)
		e.Tool = cut(e.Tool, maxEventTool)
		e.Command = cut(e.Command, maxEventCommand)
		if len(e.Files) > maxEventFiles {
			e.Files = e.Files[:maxEventFiles]
		}
		for i, f := range e.Files {
			e.Files[i] = cut(f, maxEventPath)
		}
		// Not HTML-escaped: the learner reads these lines in the redaction preview, where `&&` beats `\u0026\u0026`
		var line bytes.Buffer
		enc := json.NewEncoder(&line)
		enc.SetEscapeHTML(false)
		if enc.Encode(e) != nil {
			continue
		}
		b.Write(line.Bytes()) // Encode ends the line
	}
	return b.String()
}

// eventTime is a Unix time in milliseconds as the schema's timestamp.
func eventTime(ms int64) string {
	return time.UnixMilli(ms).UTC().Format("2006-01-02T15:04:05.000Z")
}

// relativeTo gives path relative to dir when it is inside it (as the learner sees it in the mission folder).
func relativeTo(path, dir string) string {
	if dir == "" || path == "" {
		return path
	}
	if !filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	if rel, err := filepath.Rel(dir, path); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
		return rel
	}
	return path
}
