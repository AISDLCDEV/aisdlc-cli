package redact

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// antigravityTranscript is shaped like Antigravity's transcript_full.jsonl (2026-11): one step per line; a model step
// carries tool calls without ids, and their results follow as GENERIC steps in the same order.
func antigravityTranscript(dir string) string {
	request := func(text string) string {
		return "<USER_REQUEST>\n" + text + "\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nThe current local time is: 2026-11-24T19:56:33+05:30.\n" +
			"Active Document: " + dir + "/docker-compose.override.yml (LANGUAGE_UNSPECIFIED)\n</ADDITIONAL_METADATA>\n" +
			"<USER_SETTINGS_CHANGE>\nThe user changed setting `Model Selection` to Gemini.\n</USER_SETTINGS_CHANGE>"
	}
	call := func(name string, args map[string]any) map[string]any {
		return map[string]any{"name": name, "args": args}
	}
	result := func(at, text string) string {
		return "Created At: " + at + "\nCompleted At: " + at + "\nCreated At: " + at + "\nCompleted At: " + at + "\n" + text
	}
	steps := []map[string]any{
		{"step_index": 0, "source": "USER_EXPLICIT", "type": "USER_INPUT", "status": "DONE", "created_at": "2026-11-24T14:00:00Z", "content": request("an earlier chat")},
		{"step_index": 1, "source": "USER_EXPLICIT", "type": "USER_INPUT", "status": "DONE", "created_at": "2026-11-24T14:26:33Z", "content": request("look at MISSION.md, what is the issue")},
		{"step_index": 2, "source": "SYSTEM", "type": "SYSTEM_MESSAGE", "status": "DONE", "created_at": "2026-11-24T14:26:34Z", "content": "<SYSTEM_MESSAGE>subagents stopped</SYSTEM_MESSAGE>"},
		{"step_index": 3, "source": "SYSTEM", "type": "ERROR_MESSAGE", "status": "DONE", "created_at": "2026-11-24T14:26:35Z", "error": "API error (attempt 1): No capacity available"},
		{"step_index": 4, "source": "MODEL", "type": "PLANNER_RESPONSE", "status": "DONE", "created_at": "2026-11-24T14:26:40Z", "model": "gemini-x",
			"input_tokens": 10, "output_tokens": 5, "thinking": "private chain of thought", "tool_calls": []any{
				call("read_file", map[string]any{"Path": dir + "/MISSION.md"}),
				call("run_command", map[string]any{"CommandLine": "aisdlc ask \"UTC or the account timezone?\"", "WaitMsBeforeAsync": 5000, "toolSummary": "Ask the PO"}),
				call("run_command", map[string]any{"CommandLine": "cat > notes.md <<'EOF'\nx\nEOF\n./mvnw test", "Cwd": dir}),
			}},
		{"step_index": 5, "source": "MODEL", "type": "GENERIC", "status": "ERROR", "created_at": "2026-11-24T14:26:42Z", "error": "file does not exist",
			"content": "Created At: 2026-11-24T19:56:42+05:30\nCompleted At: 2026-11-24T19:56:42+05:30\nEncountered error in step execution: file does not exist"},
		{"step_index": 6, "source": "MODEL", "type": "GENERIC", "status": "DONE", "created_at": "2026-11-24T14:26:44Z", "content": result("2026-11-24T19:56:44+05:30", "Command exited with code 0.\n\nCommand output:\nUTC.")},
		{"step_index": 7, "source": "MODEL", "type": "GENERIC", "status": "DONE", "created_at": "2026-11-24T14:27:00Z", "content": result("2026-11-24T19:57:00+05:30", "Command exited with code 1.\n\nCommand output:\nBUILD FAILURE")},
		{"step_index": 8, "source": "MODEL", "type": "PLANNER_RESPONSE", "status": "DONE", "created_at": "2026-11-24T14:28:00Z", "tool_calls": []any{
			call("update_steps", map[string]any{"steps": []any{map[string]any{"status": "in_progress", "title": "Write failing tests"}, map[string]any{"status": "pending", "title": "Fix"}}}),
			call("edit_file", map[string]any{"Path": dir + "/src/A.java", "Target": "a", "Replacement": "b"}),
			call("write_file", map[string]any{"Path": dir + "/src/test/BTest.java", "Content": "class BTest {}"}),
			call("update_focus", map[string]any{"focus": "tests"}),
		}},
		{"step_index": 9, "source": "MODEL", "type": "GENERIC", "status": "DONE", "created_at": "2026-11-24T14:28:01Z", "content": result("x", "OK")},
		{"step_index": 10, "source": "MODEL", "type": "GENERIC", "status": "DONE", "created_at": "2026-11-24T14:28:02Z", "content": result("x", "Made 1 replacement in "+dir+"/src/A.java")},
		{"step_index": 11, "source": "MODEL", "type": "GENERIC", "status": "DONE", "created_at": "2026-11-24T14:28:03Z", "content": result("x", "Created file.")},
		{"step_index": 12, "source": "MODEL", "type": "GENERIC", "status": "DONE", "created_at": "2026-11-24T14:28:04Z", "content": result("x", "OK")},
		{"step_index": 13, "source": "MODEL", "type": "PLANNER_RESPONSE", "status": "DONE", "created_at": "2026-11-24T14:29:00Z", "thinking": "more private thought", "content": "Two causes: …"},
	}
	var b strings.Builder
	for _, s := range steps {
		line, _ := json.Marshal(s)
		b.Write(line)
		b.WriteString("\n")
	}
	return b.String() + "not json\n"
}

func TestAntigravityTranscriptBecomesTranscriptEvents(t *testing.T) {
	dir := "/work/agy/m001"
	since := time.Date(2026, 11, 24, 14, 15, 0, 0, time.UTC)
	events := AntigravityEvents("4bfc", []byte(antigravityTranscript(dir)), dir, since, "")
	var got []string
	for _, e := range events {
		got = append(got, e.Actor+" "+e.Kind+" "+strings.Join(e.Files, ","))
	}
	want := []string{
		"agent session_start ",
		"human user_prompt ",
		"agent file_read MISSION.md",
		"agent command ",
		"agent command ", "agent file_edit notes.md",
		"tool tool_result ", "tool tool_result ", "tool tool_result ",
		"agent plan ",
		"agent file_edit src/A.java",
		"agent file_edit src/test/BTest.java",
		"agent tool_call ",
		"tool tool_result ", "tool tool_result ", "tool tool_result ", "tool tool_result ",
		"agent agent_message ",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("events:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if events[1].Text != "look at MISSION.md, what is the issue" || events[0].TS != "2026-11-24T14:26:33.000Z" {
		t.Fatalf("prompt: %+v %+v", events[0], events[1])
	}
	if events[6].Tool != "read_file" || *events[6].ExitCode != 1 || events[7].Tool != "run_command" || *events[7].ExitCode != 0 ||
		*events[8].ExitCode != 1 || !strings.HasPrefix(events[8].Text, "Command exited with code 1") {
		t.Fatalf("results pair with calls in order: %+v %+v %+v", events[6], events[7], events[8])
	}
	if events[9].Text != "[in_progress] Write failing tests\n[pending] Fix" || events[14].Tool != "edit_file" {
		t.Fatalf("plan/result: %+v %+v", events[9], events[14])
	}
	out := MarshalEvents(events)
	for _, leak := range []string{"private chain of thought", "more private", "earlier chat", "Active Document", "Model Selection",
		"local time", "No capacity", "subagents stopped", "Created At"} {
		if strings.Contains(out, leak) {
			t.Fatalf("%q went up:\n%s", leak, out)
		}
	}
}

func TestAntigravityTranscriptsFindsOnlyThisFoldersConversations(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, "agy", "m001")
	conv := func(id, workdir string) {
		logs := filepath.Join(home, ".gemini", "antigravity", "brain", id, ".system_generated", "logs")
		if err := os.MkdirAll(logs, 0o700); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(logs, "transcript_full.jsonl"), []byte(antigravityTranscript(workdir)), 0o600)
	}
	conv("c-here", dir)
	conv("c-other", filepath.Join(home, "m001")) // another copy of the mission: reads its files, not this folder's
	conv("c-sub", dir+"-copy")                   // a folder whose name starts with this one's

	paths := AntigravityTranscripts(dir, time.Time{})
	if len(paths) != 1 || filepath.Base(paths[0]) != "antigravity-c_here.jsonl" {
		t.Fatalf("got %v", paths)
	}
	if info, err := os.Stat(paths[0]); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("written file: %v %v", info, err)
	}
	c, err := DiscoverTranscripts(dir, []string{"antigravity:" + EventsFormat + ":" + paths[0]}, time.Time{})
	if err != nil || c[0].Agent != "antigravity" || c[0].Format != EventsFormat || strings.Contains(c[0].Redacted, home) {
		t.Fatalf("discover: %v %+v", err, c)
	}
}
