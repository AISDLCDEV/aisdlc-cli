package redact

import (
	"bufio"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// codexItems are the Codex `response_item` payloads the evaluator reads: messages, tool calls and their output.
var codexItems = map[string]bool{
	"message": true, "function_call": true, "function_call_output": true,
	"custom_tool_call": true, "custom_tool_call_output": true, "local_shell_call": true,
}

// codexContextPrefixes start the user messages Codex writes itself (AGENTS.md, environment, recovery notes), not the learner.
var codexContextPrefixes = []string{"# AGENTS.md instructions", "<environment_context>", "<user_instructions>", "<codex_internal_context"}

// KeepCodexConversation keeps only the conversation entries of a Codex session (`rollout-*.jsonl`): the session's
// folder and ID, the learner's and the agent's messages, tool calls and their output. Developer instructions, the
// context Codex adds as user messages, encrypted reasoning, token counts, settings and events are left out and counted.
func KeepCodexConversation(raw string) (string, map[string]int) {
	dropped := make(map[string]int)
	var kept []string
	for _, line := range strings.Split(strings.TrimRight(raw, "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var entry struct {
			Timestamp string         `json:"timestamp"`
			Type      string         `json:"type"`
			Payload   map[string]any `json:"payload"`
		}
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			dropped["unreadable"]++
			continue
		}
		item, _ := entry.Payload["type"].(string)
		switch {
		case entry.Type == "session_meta":
			meta := map[string]any{"timestamp": entry.Timestamp, "type": "session_meta", "payload": map[string]any{
				"id": entry.Payload["id"], "timestamp": entry.Payload["timestamp"], "cwd": entry.Payload["cwd"],
			}}
			kept = append(kept, marshalLine(meta))
		case entry.Type == "response_item" && codexItems[item]:
			if item == "message" {
				if reason := codexMessageDropped(entry.Payload); reason != "" {
					dropped[reason]++
					continue
				}
			}
			kept = append(kept, line)
		default:
			name := entry.Type
			if item != "" && (entry.Type == "response_item" || entry.Type == "event_msg") {
				name = item
			}
			if name == "" {
				name = "untyped"
			}
			dropped[name]++
		}
	}
	if len(kept) == 0 {
		return "", dropped
	}
	return strings.Join(kept, "\n") + "\n", dropped
}

// codexMessageDropped says why a Codex message is not part of the conversation, or "" to keep it.
func codexMessageDropped(p map[string]any) string {
	role, _ := p["role"].(string)
	if role != "user" && role != "assistant" {
		return role + " instructions"
	}
	if role == "assistant" {
		return ""
	}
	if meta, ok := p["internal_chat_message_metadata_passthrough"].(map[string]any); ok {
		if kinds, ok := meta["content_item_kinds"].([]any); ok && len(kinds) > 0 {
			for _, k := range kinds {
				if k == "user.text" {
					return ""
				}
			}
			return "agent context"
		}
	}
	content, _ := p["content"].([]any)
	for _, c := range content {
		block, _ := c.(map[string]any)
		text, _ := block["text"].(string)
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		context := false
		for _, prefix := range codexContextPrefixes {
			if strings.HasPrefix(text, prefix) {
				context = true
			}
		}
		if !context {
			return ""
		}
	}
	return "agent context"
}

// CodexSessionFiles returns Codex's session files (`rollout-*.jsonl`) for sessions run in missionDir (or a folder inside
// it) and last written at or after since. Codex keeps them in <home>/sessions/YYYY/MM/DD/ and
// <home>/archived_sessions/, where <home> is $CODEX_HOME or ~/.codex; the first line (`session_meta`) names the folder.
func CodexSessionFiles(missionDir string, since time.Time) []string {
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		home = filepath.Join(userHome, ".codex")
	}
	dirs := []string{filepath.Clean(missionDir)}
	if real, err := filepath.EvalSymlinks(missionDir); err == nil && real != dirs[0] {
		dirs = append(dirs, real)
	}
	var out []string
	for _, root := range []string{filepath.Join(home, "sessions"), filepath.Join(home, "archived_sessions")} {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasPrefix(d.Name(), "rollout-") || filepath.Ext(p) != ".jsonl" {
				return nil
			}
			info, err := d.Info()
			if err != nil || info.ModTime().Before(since) {
				return nil
			}
			if cwd := codexSessionFolder(p); cwd != "" && insideAny(cwd, dirs) {
				out = append(out, p)
			}
			return nil
		})
	}
	sort.Strings(out)
	return out
}

// codexSessionFolder reads the folder a Codex session ran in from its first line (`session_meta`).
func codexSessionFolder(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	line, err := bufio.NewReader(f).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return ""
	}
	var meta struct {
		Type    string `json:"type"`
		Payload struct {
			Cwd string `json:"cwd"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &meta) != nil || meta.Type != "session_meta" {
		return ""
	}
	return meta.Payload.Cwd
}

func insideAny(path string, dirs []string) bool {
	path = filepath.Clean(path)
	for _, d := range dirs {
		if path == d || strings.HasPrefix(path, d+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
