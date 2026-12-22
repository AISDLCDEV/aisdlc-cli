package redact

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func geminiCallJSON(id, name, status string, args map[string]any, output, errText string) map[string]any {
	resp := map[string]any{}
	if output != "" {
		resp["output"] = output
	}
	if errText != "" {
		resp["error"] = errText
	}
	c := map[string]any{"id": id, "name": name, "args": args, "status": status, "timestamp": "2026-11-24T11:48:52.555Z"}
	if status != "scheduled" {
		c["result"] = []any{map[string]any{"functionResponse": map[string]any{"id": id, "name": name, "response": resp}}}
	}
	return c
}

// geminiRecords is a chat shaped like Gemini CLI 0.70's: setup context, a sign-in info message, prompts, model turns
// whose tool calls are written first as scheduled and again once finished.
func geminiRecords(dir string) []map[string]any {
	scheduled := geminiCallJSON("c1", "run_shell_command", "scheduled", map[string]any{"command": "aisdlc ask 'UTC or the account timezone?'"}, "", "")
	return []map[string]any{
		{"id": "u0", "timestamp": "2026-11-24T11:40:00.000Z", "type": "user", "content": []any{map[string]any{"text": "an earlier chat"}}},
		{"id": "u1", "timestamp": "2026-11-24T11:47:47.937Z", "type": "user", "content": []any{map[string]any{"text": "<session_context>\nThis is the Gemini CLI."}}},
		{"id": "i1", "timestamp": "2026-11-24T11:47:52.299Z", "type": "info", "content": "open https://accounts.google.com/o/oauth2/v2/auth?state=abc"},
		{"id": "u2", "timestamp": "2026-11-24T11:48:40.000Z", "type": "user", "content": []any{map[string]any{"text": "what is the issue?"}}},
		{"id": "g1", "timestamp": "2026-11-24T11:48:52.555Z", "type": "gemini", "content": "", "thoughts": []any{map[string]any{"subject": "secret plan"}},
			"toolCalls": []any{scheduled}},
		{"id": "g1", "timestamp": "2026-11-24T11:48:52.555Z", "type": "gemini", "content": "", "thoughts": []any{map[string]any{"subject": "secret plan"}},
			"toolCalls": []any{
				geminiCallJSON("c1", "run_shell_command", "success", map[string]any{"command": "aisdlc ask 'UTC or the account timezone?'"}, "Output: UTC.\nProcess Group PGID: 1", ""),
				geminiCallJSON("c2", "read_file", "error", map[string]any{"file_path": dir + "/MISSION.md"}, "", "ignored by configured ignore patterns"),
				geminiCallJSON("c3", "run_shell_command", "success", map[string]any{"command": "./mvnw test", "dir_path": "."}, "Output: BUILD FAILURE\nExit Code: 1", ""),
				geminiCallJSON("c4", "replace", "success", map[string]any{"file_path": "src/A.java", "old_string": "a", "new_string": "b"}, "Successfully modified file", ""),
				geminiCallJSON("c5", "run_shell_command", "success", map[string]any{"command": "cat > notes.md <<'EOF'\nx\nEOF"}, "Output: (empty)", ""),
				geminiCallJSON("c6", "update_topic", "success", map[string]any{"title": "Reproduce", "summary": "Run the export script"}, "Current topic", ""),
				geminiCallJSON("c7", "glob", "cancelled", map[string]any{"pattern": "*"}, "", ""),
				geminiCallJSON("c8", "grep_search", "scheduled", map[string]any{"pattern": "x"}, "", ""),
			}},
		{"id": "g2", "timestamp": "2026-11-24T11:49:00.000Z", "type": "gemini", "content": "Two causes: …", "thoughts": []any{}},
	}
}

func TestGeminiChatBecomesTranscriptEvents(t *testing.T) {
	dir := "/work/m001 copy"
	var b strings.Builder
	header, _ := json.Marshal(map[string]any{"sessionId": "0f06d8a4", "projectHash": "h", "startTime": "2026-11-24T11:47:47.936Z", "kind": "main"})
	b.Write(header)
	b.WriteString("\n")
	for _, r := range geminiRecords(dir) {
		line, _ := json.Marshal(r)
		b.Write(line)
		b.WriteString("\n{\"$set\":{\"lastUpdated\":\"2026-11-24T11:49:00.000Z\"}}\n")
	}
	b.WriteString(`{"$patch":{"updates":[{"id":"g1","content":[{"functionCall":{"name":"glob"}}]}]}}` + "\n")

	since := time.Date(2026, 11, 24, 11, 45, 0, 0, time.UTC)
	session, events := GeminiEvents([]byte(b.String()), dir, since, "0.70.0")
	if session != "0f06d8a4" {
		t.Fatalf("session %q", session)
	}
	var got []string
	for _, e := range events {
		got = append(got, e.Actor+" "+e.Kind+" "+strings.Join(e.Files, ","))
	}
	want := []string{
		"agent session_start ",
		"human user_prompt ",
		"agent command ", "tool tool_result ",
		"agent file_read MISSION.md", "tool tool_result ",
		"agent command ", "tool tool_result ",
		"agent file_edit src/A.java", "tool tool_result ",
		"agent command ", "agent file_edit notes.md", "tool tool_result ",
		"agent plan ", "tool tool_result ",
		"agent tool_call ", "tool tool_result ",
		"agent tool_call ",
		"agent agent_message ",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("events:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	exit := func(i int) int { return *events[i].ExitCode }
	if exit(3) != 0 || exit(5) != 1 || exit(7) != 1 || events[5].Text != "ignored by configured ignore patterns" {
		t.Fatalf("results: %+v %+v %+v", events[3], events[5], events[7])
	}
	if events[13].Text != "Reproduce\nRun the export script" || events[0].AgentVersion != "0.70.0" {
		t.Fatalf("plan/version: %+v %+v", events[13], events[0])
	}
	out := MarshalEvents(events)
	for _, leak := range []string{"oauth2", "secret plan", "session_context", "earlier chat"} {
		if strings.Contains(out, leak) {
			t.Fatalf("%q went up:\n%s", leak, out)
		}
	}
}

func TestGeminiOlderChatDocumentAndSubAgentChat(t *testing.T) {
	doc, _ := json.Marshal(map[string]any{"sessionId": "s-old", "startTime": "2026-11-24T11:47:47.936Z", "kind": "subagent",
		"messages": geminiRecords("/w")[3:5]})
	session, events := GeminiEvents(doc, "/w", time.Time{}, "")
	if session != "s-old" || len(events) != 3 || events[1].Actor != "agent" || events[1].Kind != "agent_message" {
		t.Fatalf("a sub-agent's prompt is the main agent's: %s %+v", session, events)
	}
}

func TestGeminiTranscriptsFindsOnlyThisFoldersChats(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GEMINI_CLI_HOME", "")
	old := geminiVersion
	t.Cleanup(func() { geminiVersion = old })
	geminiVersion = func() string { return "0.70.0" }

	dir := filepath.Join(home, "m001 copy")
	other := filepath.Join(home, "m001")
	chat := func(project, root, session string) {
		chats := filepath.Join(home, ".gemini", "tmp", project, "chats")
		if err := os.MkdirAll(chats, 0o700); err != nil {
			t.Fatal(err)
		}
		if root != "" {
			_ = os.WriteFile(filepath.Join(home, ".gemini", "tmp", project, ".project_root"), []byte(root), 0o600)
		}
		var b strings.Builder
		b.WriteString(`{"sessionId":"` + session + `","startTime":"2026-11-24T11:47:47.936Z","kind":"main"}` + "\n")
		for _, r := range geminiRecords(root) {
			line, _ := json.Marshal(r)
			b.Write(line)
			b.WriteString("\n")
		}
		_ = os.WriteFile(filepath.Join(chats, "session-2026-11-24T11-47-"+session+".jsonl"), []byte(b.String()), 0o600)
	}
	chat("m001-copy", dir, "s-here") // 0.70: a short name and .project_root
	sum := sha256.Sum256([]byte(dir))
	chat(hex.EncodeToString(sum[:]), "", "s-hashed") // older: the folder's SHA-256
	chat("m001", other, "s-other")                   // another folder

	paths := GeminiTranscripts(dir, time.Date(2026, 11, 24, 11, 45, 0, 0, time.UTC))
	var names []string
	for _, p := range paths {
		names = append(names, filepath.Base(p))
		if info, err := os.Stat(p); err != nil || info.Mode().Perm() != 0o600 || filepath.Dir(p) != filepath.Join(dir, ".aisdlc", "agent-sessions") {
			t.Fatalf("written file %s: %v %v", p, info, err)
		}
	}
	if strings.Join(names, ",") != "gemini-s_hashed.jsonl,gemini-s_here.jsonl" {
		t.Fatalf("got %v", names)
	}
	c, err := DiscoverTranscripts(dir, []string{"gemini-cli:" + EventsFormat + ":" + paths[1]}, time.Time{})
	if err != nil || c[0].Agent != "gemini-cli" || strings.Contains(c[0].Redacted, home) {
		t.Fatalf("discover: %v %+v", err, c)
	}
}
