package redact

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// KeepCopilotConversation keeps only the conversation of a GitHub Copilot agent session (`events.jsonl`, written by the
// Copilot CLI and by VS Code agent mode's agent host): the session's ID, start and folder, the learner's messages, the
// agent's replies, tool calls (name and arguments) and their results (outcome, exit code, edited files, output).
// Entries are cut down to those fields; hooks, permission prompts, usage, model calls, the system prompt, the agent's
// reasoning and turn markers are left out and counted.
func KeepCopilotConversation(raw string) (string, map[string]int) {
	dropped := make(map[string]int)
	var kept []string
	for _, line := range strings.Split(strings.TrimRight(raw, "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var entry struct {
			Type      string         `json:"type"`
			Timestamp string         `json:"timestamp"`
			Data      map[string]any `json:"data"`
		}
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			dropped["unreadable"]++
			continue
		}
		d := entry.Data
		var data map[string]any
		switch entry.Type {
		case "session.start":
			ctx, _ := d["context"].(map[string]any)
			data = map[string]any{"sessionId": d["sessionId"], "startTime": d["startTime"], "context": map[string]any{"cwd": ctx["cwd"]}}
		case "user.message":
			data = map[string]any{"content": d["content"]}
		case "assistant.message":
			if content, _ := d["content"].(string); strings.TrimSpace(content) == "" {
				dropped["assistant.message without text"]++
				continue
			}
			data = map[string]any{"content": d["content"]}
		case "tool.execution_start":
			data = map[string]any{"toolCallId": d["toolCallId"], "toolName": d["toolName"], "arguments": d["arguments"]}
		case "tool.execution_complete":
			data = map[string]any{"toolCallId": d["toolCallId"], "success": d["success"]}
			for _, k := range []string{"shellExecution", "fileEdits", "result", "error"} {
				if v, ok := d[k]; ok {
					data[k] = v
				}
			}
		default:
			name := entry.Type
			if name == "" {
				name = "untyped"
			}
			dropped[name]++
			continue
		}
		kept = append(kept, marshalLine(map[string]any{"type": entry.Type, "timestamp": entry.Timestamp, "data": data}))
	}
	if len(kept) == 0 {
		return "", dropped
	}
	return strings.Join(kept, "\n") + "\n", dropped
}

// CopilotSessionFiles returns GitHub Copilot agent sessions (`session-state/<id>/events.jsonl`) run in missionDir (or a
// folder inside it) and last written at or after since. The Copilot CLI and VS Code agent mode both keep them in
// $COPILOT_HOME or ~/.copilot; the first line (`session.start`) names the folder.
func CopilotSessionFiles(missionDir string, since time.Time) []string {
	home := os.Getenv("COPILOT_HOME")
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		home = filepath.Join(userHome, ".copilot")
	}
	dirs := []string{filepath.Clean(missionDir)}
	if real, err := filepath.EvalSymlinks(missionDir); err == nil && real != dirs[0] {
		dirs = append(dirs, real)
	}
	entries, err := os.ReadDir(filepath.Join(home, "session-state"))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		p := filepath.Join(home, "session-state", e.Name(), "events.jsonl")
		info, err := os.Stat(p)
		if err != nil || info.ModTime().Before(since) {
			continue
		}
		if cwd := copilotSessionFolder(p); cwd != "" && insideAny(cwd, dirs) {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// copilotSessionFolder reads the folder a Copilot session ran in from its first line (`session.start`).
func copilotSessionFolder(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	line, err := bufio.NewReader(f).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return ""
	}
	var start struct {
		Type string `json:"type"`
		Data struct {
			Context struct {
				Cwd string `json:"cwd"`
			} `json:"context"`
		} `json:"data"`
	}
	if json.Unmarshal(line, &start) != nil || start.Type != "session.start" {
		return ""
	}
	return start.Data.Context.Cwd
}
