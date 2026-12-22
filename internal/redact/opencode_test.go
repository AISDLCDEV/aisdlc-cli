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

// openCodeExportDoc is shaped like `opencode session export` from OpenCode 2.4.1.
func openCodeExportDoc(dir string) string {
	tool := func(name, status string, input map[string]any, output string, exit *int) map[string]any {
		meta := map[string]any{"status": status, "truncated": false}
		if exit != nil {
			meta["exit"] = *exit
		}
		return map[string]any{"type": "tool", "id": "call-" + name, "name": name, "executed": false, "state": map[string]any{
			"status": status, "input": input, "content": []any{map[string]any{"type": "text", "text": output}}, "metadata": meta}}
	}
	zero, two := 0, 2
	doc := map[string]any{
		"info": map[string]any{"id": "ses_1", "time": map[string]any{"created": 1795517018195}},
		"messages": []any{
			map[string]any{"type": "user", "time": map[string]any{"created": 1795517000000}, "text": "an earlier chat in this folder"},
			map[string]any{"type": "user", "time": map[string]any{"created": 1795517018254}, "text": "diagnose MISSION.md, no fix yet"},
			map[string]any{"type": "assistant", "time": map[string]any{"created": 1795517018272}, "content": []any{
				map[string]any{"type": "reasoning", "text": "private chain of thought"},
				tool("read", "completed", map[string]any{"path": "MISSION.md"}, "1: # INC-2291", nil),
				tool("shell", "completed", map[string]any{"command": "cd " + dir + " && aisdlc ask 'UTC or the account timezone?'"}, "UTC.", &zero),
				tool("shell", "completed", map[string]any{"command": "cat > src/A.java <<'EOF'\nclass A {}\nEOF\n./mvnw test"}, "BUILD FAILURE", &two),
				tool("write", "completed", map[string]any{"path": dir + "/SOLUTION.md", "content": "# Solution"}, "Wrote SOLUTION.md", nil),
				tool("grep", "error", map[string]any{"pattern": "x"}, "", nil),
				map[string]any{"type": "text", "text": "Two causes: …"},
			}},
			map[string]any{"type": "synthetic", "time": map[string]any{"created": 1795517280254}, "text": "<background-result state=\"completed\">ok</background-result>",
				"metadata": map[string]any{"source": "shell", "exit": 0}},
			map[string]any{"type": "idle", "time": map[string]any{"created": 1795517866331}, "outcome": "succeeded"},
		},
	}
	b, _ := json.Marshal(doc)
	return string(b)
}

func TestOpenCodeExportBecomesTranscriptEvents(t *testing.T) {
	dir := "/work/m001"
	since := time.UnixMilli(1795517010000)
	events, err := OpenCodeEvents([]byte(openCodeExportDoc(dir)), dir, since, "2.4.1")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range events {
		got = append(got, e.Actor+" "+e.Kind+" "+strings.Join(e.Files, ","))
		if e.Session != "ses_1" || !strings.HasSuffix(e.TS, "Z") {
			t.Fatalf("session/ts: %+v", e)
		}
	}
	want := []string{
		"agent session_start ",
		"human user_prompt ",
		"agent file_read MISSION.md", "tool tool_result ",
		"agent command ", "tool tool_result ",
		"agent command ", "agent file_edit src/A.java", "tool tool_result ",
		"agent file_edit SOLUTION.md", "tool tool_result ",
		"agent tool_call ", "tool tool_result ",
		"agent agent_message ",
		"tool tool_result ",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("events:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if events[0].AgentVersion != "2.4.1" || events[1].Text != "diagnose MISSION.md, no fix yet" {
		t.Fatalf("start/prompt: %+v %+v", events[0], events[1])
	}
	if !strings.Contains(events[4].Command, "aisdlc ask") || *events[5].ExitCode != 0 || *events[8].ExitCode != 2 {
		t.Fatalf("command/exit codes: %+v %+v %+v", events[4], events[5], events[8])
	}
	if events[11].Tool != "grep" || events[12].ExitCode == nil || *events[12].ExitCode != 1 {
		t.Fatalf("a failed tool is a result with exit 1: %+v", events[12])
	}
	if out := MarshalEvents(events); strings.Contains(out, "private chain of thought") || strings.Contains(out, "earlier chat") {
		t.Fatalf("reasoning or a chat before the session went up:\n%s", out)
	}
}

func TestMarshalEventsKeepsToTheSchemasLimits(t *testing.T) {
	files := make([]string, 250)
	for i := range files {
		files[i] = strings.Repeat("d/", 300) + fmt.Sprint(i)
	}
	out := MarshalEvents([]TranscriptEvent{{TS: eventTime(0), Session: "s", Actor: "agent", Kind: "file_edit",
		Text: strings.Repeat("é", 9000), Command: strings.Repeat("x", 5000), Files: files}})
	var e map[string]any
	if err := json.Unmarshal([]byte(out), &e); err != nil {
		t.Fatal(err)
	}
	if e["schema_version"] != "0.1" || len(e["text"].(string)) > maxEventText || len(e["command"].(string)) != maxEventCommand ||
		len(e["files"].([]any)) != maxEventFiles || len(e["files"].([]any)[0].(string)) != maxEventPath {
		t.Fatalf("limits not kept: text %d, command %d, files %d", len(e["text"].(string)), len(e["command"].(string)), len(e["files"].([]any)))
	}
	if _, ok := e["exit_code"]; ok {
		t.Fatal("no exit code means none in the line")
	}
}

func TestOpenCodeTranscriptsExportsThisFoldersSessionsForThePreview(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, "m001")
	if err := os.MkdirAll(filepath.Join(dir, ".aisdlc"), 0o700); err != nil {
		t.Fatal(err)
	}
	since := time.UnixMilli(1795517010000)
	var exported []string
	old := openCodeRun
	t.Cleanup(func() { openCodeRun = old })
	openCodeRun = func(runDir string, _ time.Duration, args ...string) ([]byte, error) {
		if runDir != dir {
			t.Fatalf("ran in %s", runDir)
		}
		switch strings.Join(args, " ") {
		case "session list --format json -n 50":
			return []byte(fmt.Sprintf(`[{"id":"ses_1","directory":%q,"updated":1795521518477},
				{"id":"ses_other","directory":"/elsewhere","updated":1795521518477},
				{"id":"ses_old","directory":%q,"updated":1795500000000}]`, dir, dir)), nil
		case "--version":
			return []byte("opencode v2.4.1\n"), nil
		case "session export ses_1":
			exported = append(exported, "ses_1")
			return []byte(openCodeExportDoc(dir)), nil
		}
		return nil, fmt.Errorf("unexpected opencode %v", args)
	}

	paths := OpenCodeTranscripts(dir, since)
	want := filepath.Join(dir, ".aisdlc", "agent-sessions", "opencode-ses_1.jsonl")
	if len(paths) != 1 || paths[0] != want || strings.Join(exported, ",") != "ses_1" {
		t.Fatalf("paths %v, exported %v", paths, exported)
	}
	if info, err := os.Stat(want); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("written file: %v %v", info, err)
	}

	candidates, err := DiscoverTranscripts(dir, []string{"opencode:" + EventsFormat + ":" + want}, since)
	if err != nil || len(candidates) != 1 {
		t.Fatalf("discover: %v %v", candidates, err)
	}
	c := candidates[0]
	if c.Agent != "opencode" || c.Format != EventsFormat || strings.Contains(c.Redacted, home) || !strings.Contains(c.Redacted, `"cd ~/m001 && aisdlc ask`) {
		t.Fatalf("candidate: %s %s\n%s", c.Agent, c.Format, c.Redacted)
	}
}

func TestOpenCodeTranscriptsWithoutOpenCodeFindsNothing(t *testing.T) {
	old := openCodeRun
	t.Cleanup(func() { openCodeRun = old })
	openCodeRun = func(string, time.Duration, ...string) ([]byte, error) { return nil, fmt.Errorf("not installed") }
	if paths := OpenCodeTranscripts(t.TempDir(), time.Time{}); len(paths) != 0 {
		t.Fatalf("got %v", paths)
	}
}
