package redact

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// piSession is shaped like a pi 1.6 session file (format version 3): a header with the working folder, then entries
// that point at their parent; a tool result names its call's id.
func piSession(id, dir string) string {
	text := func(s string) []any { return []any{map[string]any{"type": "text", "text": s}} }
	msg := func(ts string, m map[string]any) map[string]any {
		return map[string]any{"type": "message", "id": ts[17:23], "parentId": "p", "timestamp": ts, "message": m}
	}
	call := func(id, name string, args map[string]any) map[string]any {
		return map[string]any{"type": "toolCall", "id": id, "name": name, "arguments": args}
	}
	result := func(ts, id, tool, out string, isErr bool) map[string]any {
		return msg(ts, map[string]any{"role": "toolResult", "toolCallId": id, "toolName": tool, "content": text(out), "isError": isErr})
	}
	assistant := func(ts string, content ...any) map[string]any {
		return msg(ts, map[string]any{"role": "assistant", "content": content, "model": "some-model",
			"usage": map[string]any{"totalTokens": 99}, "stopReason": "toolUse"})
	}
	entries := []map[string]any{
		{"type": "session", "version": 3, "id": id, "timestamp": "2026-11-24T17:58:06.822Z", "cwd": dir},
		{"type": "thinking_level_change", "id": "t1", "parentId": nil, "timestamp": "2026-11-24T17:58:06.851Z", "thinkingLevel": "off"},
		{"type": "model_change", "id": "m1", "parentId": "t1", "timestamp": "2026-11-24T17:59:04.040Z", "provider": "p", "modelId": "some-model"},
		msg("2026-11-24T17:59:26.173Z", map[string]any{"role": "system", "content": "", "sections": map[string]any{"preamble": "You are a coding assistant running inside pi"}}),
		msg("2026-11-24T17:59:26.174Z", map[string]any{"role": "user", "content": text("read MISSION.md, what is the issue")}),
		assistant("2026-11-24T17:59:30.790Z",
			map[string]any{"type": "thinking", "thinking": "private chain of thought", "thinkingSignature": "{\"encrypted_content\":\"x\"}"},
			call("c1", "read", map[string]any{"path": "MISSION.md", "offset": 1, "limit": 100}),
			call("c2", "bash", map[string]any{"command": "aisdlc ask -role product_owner 'UTC or the account timezone?'", "timeout": 60}),
			call("c3", "bash", map[string]any{"command": "cat > docs/answers.md <<'EOF'\nUTC\nEOF\n./mvnw test"}),
			call("c4", "edit", map[string]any{"path": dir + "/src/A.java", "edits": []any{map[string]any{"oldText": "a", "newText": "b"}}}),
			call("c5", "write", map[string]any{"path": "src/main/resources/db/migration/V8__x.sql", "content": "create table x();"}),
			call("c6", "grep", map[string]any{"pattern": "Timezone"})),
		result("2026-11-24T17:59:30.801Z", "c1", "read", "# INC-2291", false),
		result("2026-11-24T17:59:31.000Z", "c2", "bash", "UTC.", false),
		result("2026-11-24T17:59:40.000Z", "c3", "bash", strings.Repeat("x", 3000)+"\n[ERROR] Tests run: 2, Failures: 2\n\n\nCommand exited with code 1", true),
		result("2026-11-24T17:59:41.000Z", "c4", "edit", "Successfully replaced 1 block(s) in src/A.java.", false),
		result("2026-11-24T17:59:42.000Z", "c5", "write", "Wrote file", false),
		result("2026-11-24T17:59:43.000Z", "c6", "grep", "Could not find oldText", true),
		msg("2026-11-24T18:00:00.000Z", map[string]any{"role": "bashExecution", "command": "git status --short", "output": " M src/A.java", "exitCode": 0}),
		{"type": "compaction", "id": "k1", "parentId": "p", "timestamp": "2026-11-24T18:00:30.000Z", "summary": "earlier events, summarised"},
		assistant("2026-11-24T18:01:00.000Z", map[string]any{"type": "text", "text": "Two causes: …", "textSignature": "{\"phase\":\"final_answer\"}"}),
	}
	var b strings.Builder
	for _, e := range entries {
		line, _ := json.Marshal(e)
		b.Write(line)
		b.WriteString("\n")
	}
	return b.String() + "not json\n"
}

func TestPiSessionBecomesTranscriptEvents(t *testing.T) {
	dir := "/work/pi/m001"
	since := time.Date(2026, 11, 24, 17, 59, 0, 0, time.UTC) // after the header: the session still has an id
	events := PiEvents([]byte(piSession("01a2", dir)), dir, since)
	var got []string
	for _, e := range events {
		got = append(got, e.Actor+" "+e.Kind+" "+strings.Join(e.Files, ","))
	}
	want := []string{
		"agent session_start ",
		"human user_prompt ",
		"agent file_read MISSION.md",
		"agent command ",
		"agent command ", "agent file_edit docs/answers.md",
		"agent file_edit src/A.java",
		"agent file_edit src/main/resources/db/migration/V8__x.sql",
		"agent tool_call ",
		"tool tool_result ", "tool tool_result ", "tool tool_result ", "tool tool_result ", "tool tool_result ", "tool tool_result ",
		"human command ", "tool tool_result ",
		"agent agent_message ",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("events:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if events[0].Session != "01a2" || events[0].TS != "2026-11-24T17:59:04.040Z" {
		t.Fatalf("session start: %+v", events[0])
	}
	if events[9].ExitCode != nil || *events[10].ExitCode != 0 || *events[11].ExitCode != 1 || *events[14].ExitCode != 1 {
		t.Fatalf("exit codes: %+v %+v %+v %+v", events[9], events[10], events[11], events[14])
	}
	if len(events[11].Text) > maxToolOutput || !strings.HasSuffix(events[11].Text, "Command exited with code 1") {
		t.Fatalf("a long result keeps its end: %d %q", len(events[11].Text), events[11].Text[len(events[11].Text)-40:])
	}
	if events[15].Command != "git status --short" || *events[16].ExitCode != 0 {
		t.Fatalf("the learner's ! command: %+v %+v", events[15], events[16])
	}
	out := MarshalEvents(events)
	for _, leak := range []string{"private chain of thought", "encrypted_content", "You are a coding assistant", "earlier events", "totalTokens", "some-model"} {
		if strings.Contains(out, leak) {
			t.Fatalf("%q went up:\n%s", leak, out)
		}
	}
}

func TestPiTranscriptsFindsOnlyThisFoldersSessions(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PI_CODING_AGENT_DIR", "")
	dir := filepath.Join(home, "pi", "m001")
	session := func(folder, id, cwd string) {
		d := filepath.Join(home, ".pi", "agent", "sessions", folder)
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(d, "2026-11-24T17-58-06-822Z_"+id+".jsonl"), []byte(piSession(id, cwd)), 0o600)
	}
	session("--work-pi-m001--", "s-here", dir)
	session("--work-m001--", "s-other", filepath.Join(home, "m001"))
	session("--work-pi-m001-copy--", "s-copy", dir+"-copy")
	_ = os.WriteFile(filepath.Join(home, ".pi", "agent", "auth.json"), []byte(`{"key":"sk-never"}`), 0o600)

	paths := PiTranscripts(dir, time.Time{})
	if len(paths) != 1 || filepath.Base(paths[0]) != "pi-s_here.jsonl" {
		t.Fatalf("got %v", paths)
	}
	if info, err := os.Stat(paths[0]); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("written file: %v %v", info, err)
	}
	c, err := DiscoverTranscripts(dir, []string{"pi:" + EventsFormat + ":" + paths[0]}, time.Time{})
	if err != nil || c[0].Agent != "pi" || strings.Contains(c[0].Redacted, home) || strings.Contains(c[0].Redacted, "sk-never") {
		t.Fatalf("discover: %v %+v", err, c)
	}
}
