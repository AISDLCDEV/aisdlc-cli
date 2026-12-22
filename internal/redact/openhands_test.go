package redact

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// openHandsEventFiles is a conversation shaped like the OpenHands app's (agent canvas, 2026-11): one JSON document per
// event, timestamps in local time without a zone.
func openHandsEventFiles(dir string) [][]byte {
	text := func(s string) []any { return []any{map[string]any{"type": "text", "text": s, "cache_prompt": false}} }
	thought := []any{map[string]any{"type": "text", "text": "private chain of thought"}}
	action := func(ts, tool string, a map[string]any) map[string]any {
		return map[string]any{"timestamp": ts, "source": "agent", "kind": "ActionEvent", "tool_name": tool, "action": a,
			"thought": thought, "thinking_blocks": thought, "summary": "do it"}
	}
	obs := func(ts, tool string, o map[string]any) map[string]any {
		return map[string]any{"timestamp": ts, "source": "environment", "kind": "ObservationEvent", "tool_name": tool, "observation": o}
	}
	zero, two, running := 0, 2, -1
	docs := []map[string]any{
		{"timestamp": "2026-11-24T19:00:00.000000", "source": "user", "kind": "MessageEvent", "llm_message": map[string]any{"role": "user", "content": text("an earlier chat")}},
		{"timestamp": "2026-11-24T19:13:05.302444", "source": "agent", "kind": "SystemPromptEvent", "system_prompt": map[string]any{"text": "You are OpenHands"}},
		{"timestamp": "2026-11-24T19:13:05.362920", "source": "user", "kind": "MessageEvent", "llm_message": map[string]any{"role": "user", "content": text("look at MISSION.md, what is the issue")}},
		{"timestamp": "2026-11-24T19:13:05.400000", "source": "environment", "kind": "ConversationStateUpdateEvent", "key": "execution_status", "value": "running"},
		action("2026-11-24T19:13:11.000000", "terminal", map[string]any{"kind": "TerminalAction", "command": "aisdlc ask -role product_owner 'UTC or the account timezone?'", "is_input": false}),
		{"timestamp": "2026-11-24T19:13:11.100000", "source": "environment", "kind": "SecurityAnalysisEvent", "risk": "LOW"},
		obs("2026-11-24T19:13:12.000000", "terminal", map[string]any{"kind": "TerminalObservation", "content": text("UTC."), "exit_code": zero,
			"metadata": map[string]any{"username": "learner", "hostname": "learners-laptop"}}),
		action("2026-11-24T19:14:00.000000", "terminal", map[string]any{"kind": "TerminalAction", "command": "python3 - <<'PY'\nfrom pathlib import Path\nroot=Path('src/pay')\np=root/'View.java'; p.write_text(p.read_text())\nPY\n./mvnw test > /tmp/t.log"}),
		obs("2026-11-24T19:14:30.000000", "terminal", map[string]any{"kind": "TerminalObservation", "content": text("BUILD FAILURE"), "exit_code": two}),
		action("2026-11-24T19:15:00.000000", "terminal", map[string]any{"kind": "TerminalAction", "command": "C-c", "is_input": true}),
		obs("2026-11-24T19:15:01.000000", "terminal", map[string]any{"kind": "TerminalObservation", "content": text("^C"), "exit_code": running}),
		action("2026-11-24T19:16:00.000000", "file_editor", map[string]any{"kind": "FileEditorAction", "command": "view", "path": dir + "/MISSION.md"}),
		obs("2026-11-24T19:16:00.100000", "file_editor", map[string]any{"kind": "FileEditorObservation", "content": text("# INC-2291"), "command": "view"}),
		action("2026-11-24T19:17:00.000000", "file_editor", map[string]any{"kind": "FileEditorAction", "command": "str_replace", "path": dir + "/SOLUTION.md", "old_str": "a", "new_str": "b"}),
		obs("2026-11-24T19:17:00.100000", "file_editor", map[string]any{"kind": "FileEditorObservation", "content": text("No replacement was performed"), "is_error": true}),
		action("2026-11-24T19:18:00.000000", "task_tracker", map[string]any{"kind": "TaskTrackerAction", "command": "plan", "task_list": []any{
			map[string]any{"title": "Write failing tests", "notes": "", "status": "done"}, map[string]any{"title": "Fix", "notes": "keep pending", "status": "in_progress"}}}),
		action("2026-11-24T19:19:00.000000", "invoke_skill", map[string]any{"kind": "InvokeSkillAction", "name": "docker"}),
		{"timestamp": "2026-11-24T19:19:30.000000", "source": "environment", "kind": "Condensation", "summary": "earlier events"},
		{"timestamp": "2026-11-24T19:20:00.000000", "source": "agent", "kind": "MessageEvent", "llm_message": map[string]any{"role": "assistant", "content": text("Two causes: …"), "thinking_blocks": thought}},
		{"timestamp": "2026-11-24T19:21:00.000000", "source": "agent", "kind": "AgentErrorEvent", "tool_name": "terminal", "error": "tool crashed"},
	}
	var out [][]byte
	for _, d := range docs {
		b, _ := json.Marshal(d)
		out = append(out, b)
	}
	return append(out, []byte("not json"))
}

func TestOpenHandsConversationBecomesTranscriptEvents(t *testing.T) {
	t.Setenv("TZ", "Asia/Kolkata")
	oldLocal := time.Local
	time.Local, _ = time.LoadLocation("Asia/Kolkata")
	t.Cleanup(func() { time.Local = oldLocal })

	dir := "/work/m001"
	since := time.Date(2026, 11, 24, 13, 40, 0, 0, time.UTC) // 19:10 in Kolkata: the 19:00 chat is before it
	events := OpenHandsEvents("c99", openHandsEventFiles(dir), dir, since, "")
	var got []string
	for _, e := range events {
		got = append(got, e.Actor+" "+e.Kind+" "+strings.Join(e.Files, ","))
	}
	want := []string{
		"agent session_start ",
		"human user_prompt ",
		"agent command ", "tool tool_result ",
		"agent command ", "agent file_edit src/pay/View.java", "tool tool_result ",
		"agent tool_call ", "tool tool_result ",
		"agent file_read MISSION.md", "tool tool_result ",
		"agent file_edit SOLUTION.md", "tool tool_result ",
		"agent plan ",
		"agent tool_call ",
		"agent agent_message ",
		"tool tool_result ",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("events:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if events[0].TS != "2026-11-24T13:43:05.302Z" || events[0].Session != "c99" {
		t.Fatalf("local time without a zone is this machine's: %+v", events[0])
	}
	if *events[3].ExitCode != 0 || *events[6].ExitCode != 2 || events[8].ExitCode != nil || *events[12].ExitCode != 1 || *events[16].ExitCode != 1 {
		t.Fatalf("exit codes: %+v %+v %+v %+v %+v", events[3], events[6], events[8], events[12], events[16])
	}
	if events[7].Command != "" || !strings.HasPrefix(events[7].Text, "terminal input") {
		t.Fatalf("keys sent to a running command are not a command: %+v", events[7])
	}
	if events[13].Text != "[done] Write failing tests\n[in_progress] Fix: keep pending" {
		t.Fatalf("plan: %q", events[13].Text)
	}
	out := MarshalEvents(events)
	for _, leak := range []string{"private chain of thought", "earlier chat", "You are OpenHands", "learners-laptop", "earlier events"} {
		if strings.Contains(out, leak) {
			t.Fatalf("%q went up:\n%s", leak, out)
		}
	}
}

func TestOpenHandsTranscriptsFindsOnlyThisFoldersConversations(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OPENHANDS_HOME", filepath.Join(home, ".openhands"))
	dir := filepath.Join(home, "openhands", "m001")
	conv := func(sub, id, workdir string) {
		c := filepath.Join(home, ".openhands", sub, id)
		if err := os.MkdirAll(filepath.Join(c, "events"), 0o700); err != nil {
			t.Fatal(err)
		}
		state, _ := json.Marshal(map[string]any{"id": id, "workspace": map[string]any{"working_dir": workdir, "kind": "LocalWorkspace"},
			"secret_registry": map[string]any{"API_KEY": "sk-should-never-go-up"}})
		_ = os.WriteFile(filepath.Join(c, "base_state.json"), state, 0o600)
		for i, b := range openHandsEventFiles(workdir) {
			_ = os.WriteFile(filepath.Join(c, "events", fmt.Sprintf("event-%05d-x.json", i)), b, 0o600)
		}
	}
	conv(filepath.Join("agent-canvas", "dev_conversations"), "c-app", dir) // the desktop app
	conv("conversations", "c-cli", dir)                                    // the CLI
	conv(filepath.Join("agent-canvas", "dev_conversations"), "c-other", filepath.Join(home, "elsewhere"))

	paths := OpenHandsTranscripts(dir, time.Time{})
	var names []string
	for _, p := range paths {
		names = append(names, filepath.Base(p))
		if info, err := os.Stat(p); err != nil || info.Mode().Perm() != 0o600 || filepath.Dir(p) != filepath.Join(dir, ".aisdlc", "agent-sessions") {
			t.Fatalf("written file %s: %v %v", p, info, err)
		}
	}
	if strings.Join(names, ",") != "openhands-c_app.jsonl" {
		t.Fatalf("got %v", names)
	}
	c, err := DiscoverTranscripts(dir, []string{"openhands:" + EventsFormat + ":" + paths[0]}, time.Time{})
	if err != nil || c[0].Agent != "openhands" || strings.Contains(c[0].Redacted, home) || strings.Contains(c[0].Redacted, "sk-should") {
		t.Fatalf("discover: %v %+v", err, c)
	}
}
