package redact

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// codexSession is shaped like a Codex 0.166 rollout file (VS Code extension, JavaScript `exec` tool).
func codexSession(cwd string) string {
	return strings.Join([]string{
		`{"timestamp":"2026-11-05T21:03:15.850Z","type":"session_meta","payload":{"id":"01a1ad85","timestamp":"2026-11-05T21:03:15.850Z","cwd":"` + cwd + `","creator_account_id":"18d2ea50-bd6e","base_instructions":{"text":"You are Codex"},"git":{"branch":"main"}}}`,
		`{"timestamp":"2026-11-05T21:03:16Z","type":"event_msg","payload":{"type":"task_started","turn_id":"t1"}}`,
		`{"timestamp":"2026-11-05T21:03:16Z","type":"response_item","payload":{"type":"message","role":"developer","content":[{"type":"input_text","text":"You are Codex, an agent"}]}}`,
		`{"timestamp":"2026-11-05T21:03:16Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"# AGENTS.md instructions for ` + cwd + `"},{"type":"input_text","text":"<environment_context>"}],"internal_chat_message_metadata_passthrough":{"content_item_kinds":["agents_md.instructions","environments.environment_context"]}}}`,
		`{"timestamp":"2026-11-05T21:03:16Z","type":"turn_context","payload":{"cwd":"` + cwd + `"}}`,
		`{"timestamp":"2026-11-05T21:03:17Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"solve the problem in AGENTS.md"}],"internal_chat_message_metadata_passthrough":{"content_item_kinds":["user.text"]}}}`,
		`{"timestamp":"2026-11-05T21:03:18Z","type":"response_item","payload":{"type":"reasoning","summary":[],"encrypted_content":"gAAAAABq7O9E"}}`,
		`{"timestamp":"2026-11-05T21:03:19Z","type":"response_item","payload":{"type":"custom_tool_call","name":"exec","call_id":"c1","input":"text(await tools.exec_command({cmd:\"aisdlc ask -role product_owner 'UTC or the account timezone?'\"}));"}}`,
		`{"timestamp":"2026-11-05T21:03:20Z","type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"c1","output":[{"type":"input_text","text":"{\"exit_code\":0,\"output\":\"UTC.\"}"}]}}`,
		`{"timestamp":"2026-11-05T21:03:20Z","type":"event_msg","payload":{"type":"token_count","info":{}}}`,
		`{"timestamp":"2026-11-05T21:03:21Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Mail ana.learner@gmail.com with the fix"}]}}`,
		`{"timestamp":"2026-11-05T21:03:22Z","type":"token_usage_record","usage":{}}`,
	}, "\n") + "\n"
}

func TestKeepCodexConversationKeepsOnlyTheConversation(t *testing.T) {
	kept, dropped := KeepCodexConversation(codexSession("/work/m001"))
	lines := strings.Split(strings.TrimRight(kept, "\n"), "\n")
	if len(lines) != 5 {
		t.Fatalf("expected meta, prompt, tool call, output and reply, got %d lines:\n%s", len(lines), kept)
	}
	if !strings.Contains(lines[0], `"cwd":"/work/m001"`) || strings.Contains(lines[0], "18d2ea50") || strings.Contains(lines[0], "You are Codex") {
		t.Fatalf("expected session_meta cut down to id, time and folder, got %s", lines[0])
	}
	for _, gone := range []string{"AGENTS.md instructions", "You are Codex, an agent", "encrypted_content", "token_count", "turn_context"} {
		if strings.Contains(kept, gone) {
			t.Fatalf("expected %q left out, got:\n%s", gone, kept)
		}
	}
	want := map[string]int{"task_started": 1, "developer instructions": 1, "agent context": 1, "turn_context": 1,
		"reasoning": 1, "token_count": 1, "token_usage_record": 1}
	for k, v := range want {
		if dropped[k] != v {
			t.Fatalf("unexpected dropped entries: %v", dropped)
		}
	}
}

func TestCodexContextMessagesWithoutMetadataAreLeftOut(t *testing.T) {
	raw := `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>\n  <cwd>/w</cwd>"}]}}` + "\n" +
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"fix it"}]}}` + "\n"
	kept, dropped := KeepCodexConversation(raw)
	if strings.Contains(kept, "environment_context") || !strings.Contains(kept, "fix it") || dropped["agent context"] != 1 {
		t.Fatalf("expected only the learner's prompt, got %q %v", kept, dropped)
	}
}

func TestCodexSessionFilesReadsOnlyThisFoldersSessionsSinceTheStart(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	mission := "/work/m001-pilot-python-fastapi"
	start := time.Now().Add(-time.Hour)
	day := filepath.Join(home, "sessions", "2026", "11", "06")
	archived := filepath.Join(home, "archived_sessions")
	for _, d := range []string{day, archived} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p, cwd string, mod time.Time) {
		if err := os.WriteFile(p, []byte(codexSession(cwd)), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(day, "rollout-a.jsonl"), mission, time.Now())
	write(filepath.Join(day, "rollout-sub.jsonl"), mission+"/app", time.Now())
	write(filepath.Join(archived, "rollout-old.jsonl"), mission, start.Add(-time.Hour))
	write(filepath.Join(day, "rollout-other.jsonl"), mission+"-2", time.Now())
	write(filepath.Join(day, "notes.jsonl"), mission, time.Now())

	got := CodexSessionFiles(mission, start)
	if len(got) != 2 || filepath.Base(got[0]) != "rollout-a.jsonl" || filepath.Base(got[1]) != "rollout-sub.jsonl" {
		t.Fatalf("expected this folder's sessions since the start, got %v", got)
	}
}

func TestDiscoverTranscriptsCleansAndRedactsACodexSession(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := t.TempDir()
	p := filepath.Join(dir, "rollout-a.jsonl")
	raw := codexSession(home + "/m001")
	if err := os.WriteFile(p, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := DiscoverTranscripts(dir, []string{"codex:codex-jsonl:" + p}, time.Time{})
	if err != nil || len(got) != 1 {
		t.Fatalf("unexpected discovery: %v %+v", err, got)
	}
	c := got[0]
	if c.Agent != "codex-cli" || c.Format != "codex-jsonl" || c.Summary.LineCount != 5 || c.Summary.OriginalLines != 12 {
		t.Fatalf("unexpected candidate: %+v", c.Summary)
	}
	if strings.Contains(c.Redacted, home) || strings.Contains(c.Redacted, "ana.learner@gmail.com") || !strings.Contains(c.Redacted, `"cwd":"~/m001"`) {
		t.Fatalf("expected home folder and email redacted, got:\n%s", c.Redacted)
	}
	if c.Summary.DroppedEntries["reasoning"] != 1 {
		t.Fatalf("expected dropped entries counted, got %v", c.Summary.DroppedEntries)
	}
}

func TestTypedAgentNamesBecomeTheSchemasNames(t *testing.T) {
	for typed, want := range map[string]string{"codex": "codex-cli", "copilot": "copilot-cli", "aider": "other", "cursor": "cursor", "opencode": "opencode", "openhands": "openhands", "antigravity": "antigravity", "agy": "antigravity", "pi": "pi"} {
		if agent, _, _ := InferAgentAndFormat(typed + ":some-format:/t/x.jsonl"); agent != want {
			t.Fatalf("%s: expected %s, got %s", typed, want, agent)
		}
	}
	if agent, _, _ := InferAgentAndFormat("/t/codex-session.jsonl"); agent != "codex-cli" {
		t.Fatalf("expected codex-cli from the file name, got %s", agent)
	}
}

func TestHandAddedTranscriptsAreNamedByFileNameAndExtension(t *testing.T) {
	for path, want := range map[string][2]string{
		"/t/chat.md":                {"other", "markdown"},
		"/t/gemini-session.md":      {"gemini-cli", "markdown"},
		"/t/notes.txt":              {"other", "markdown"},
		"/t/export.jsonl":           {"other", "jsonl"},
		"/t/claude-session.jsonl":   {"claude-code", "claude-code-jsonl"},
		"/t/copilot-events.jsonl":   {"copilot-cli", "copilot-events-jsonl"},
		"/t/cursor-transcript.json": {"cursor", "cursor-jsonl"},
	} {
		if agent, format, _ := InferAgentAndFormat(path); agent != want[0] || format != want[1] {
			t.Fatalf("%s: expected %v, got %s %s", path, want, agent, format)
		}
	}
}
