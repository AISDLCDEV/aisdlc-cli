package redact

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// copilotSession is shaped like a Copilot agent session (copilot-agent 1.0.100, VS Code agent host).
func copilotSession(cwd string) string {
	return strings.Join([]string{
		`{"type":"session.start","data":{"sessionId":"25622fd2","startTime":"2026-11-06T06:48:57.485Z","selectedModel":"auto","context":{"cwd":"` + cwd + `","gitRoot":"` + cwd + `","branch":"main"}},"id":"e1","timestamp":"2026-11-06T06:48:57.500Z"}`,
		`{"type":"system.message","data":{"role":"system","content":"You are an AI assistant using Copilot SDK"},"timestamp":"2026-11-06T06:49:01Z"}`,
		`{"type":"hook.start","data":{"hookType":"userPromptSubmitted","input":{"prompt":"solve MISSION.md"}},"timestamp":"2026-11-06T06:49:01Z"}`,
		`{"type":"user.message","data":{"content":"solve MISSION.md","transformedContent":"<current_datetime>…</current_datetime>","attachments":[]},"timestamp":"2026-11-06T06:49:01.926Z"}`,
		`{"type":"assistant.turn_start","data":{"turnId":"0"},"timestamp":"2026-11-06T06:49:01.939Z"}`,
		`{"type":"assistant.message","data":{"content":"I'll read the mission.","toolRequests":[{"toolCallId":"c1"}],"reasoningText":"thinking","encryptedContent":"gAAA"},"timestamp":"2026-11-06T06:49:08Z"}`,
		`{"type":"assistant.message","data":{"content":"","toolRequests":[{"toolCallId":"c2"}]},"timestamp":"2026-11-06T06:49:08Z"}`,
		`{"type":"permission.requested","data":{"permissionRequest":{"kind":"shell"}},"timestamp":"2026-11-06T06:49:08Z"}`,
		`{"type":"tool.execution_start","data":{"toolCallId":"c1","toolName":"bash","arguments":{"command":"aisdlc ask \"UTC or the account timezone?\"","description":"Ask the product owner"},"model":"gpt-6-luna","turnId":"0"},"timestamp":"2026-11-06T06:49:09Z"}`,
		`{"type":"tool.execution_complete","data":{"toolCallId":"c1","success":true,"shellExecution":{"exitCode":0},"result":{"content":"UTC."},"toolTelemetry":{"properties":{}},"model":"gpt-6-luna"},"timestamp":"2026-11-06T06:49:10Z"}`,
		`{"type":"session.usage_record","data":{"usage":{"inputTokens":16112}},"timestamp":"2026-11-06T06:49:10Z"}`,
	}, "\n") + "\n"
}

func TestKeepCopilotConversationKeepsOnlyTheConversation(t *testing.T) {
	kept, dropped := KeepCopilotConversation(copilotSession("/work/m001"))
	lines := strings.Split(strings.TrimRight(kept, "\n"), "\n")
	if len(lines) != 5 {
		t.Fatalf("expected start, prompt, reply, tool call and result, got %d lines:\n%s", len(lines), kept)
	}
	for _, gone := range []string{"Copilot SDK", "transformedContent", "reasoningText", "gAAA", "toolTelemetry", "gpt-6-luna", "gitRoot", "inputTokens", "hookType"} {
		if strings.Contains(kept, gone) {
			t.Fatalf("expected %q left out, got:\n%s", gone, kept)
		}
	}
	for _, want := range []string{`"cwd":"/work/m001"`, `"content":"solve MISSION.md"`, `aisdlc ask`, `"exitCode":0`, `"timestamp":"2026-11-06T06:49:09Z"`} {
		if !strings.Contains(kept, want) {
			t.Fatalf("expected %q kept, got:\n%s", want, kept)
		}
	}
	want := map[string]int{"system.message": 1, "hook.start": 1, "assistant.turn_start": 1, "assistant.message without text": 1,
		"permission.requested": 1, "session.usage_record": 1}
	for k, v := range want {
		if dropped[k] != v {
			t.Fatalf("unexpected dropped entries: %v", dropped)
		}
	}
}

func TestCopilotSessionFilesReadsOnlyThisFoldersSessionsSinceTheStart(t *testing.T) {
	home := t.TempDir()
	t.Setenv("COPILOT_HOME", home)
	mission := "/work/m001-pilot-dotnet"
	start := time.Now().Add(-time.Hour)
	write := func(id, cwd string, mod time.Time) {
		dir := filepath.Join(home, "session-state", id)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "events.jsonl")
		if err := os.WriteFile(p, []byte(copilotSession(cwd)), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	write("a", mission, time.Now())
	write("b", mission+"/src", time.Now())
	write("c", mission, start.Add(-time.Hour))
	write("d", "/home/x/.copilot/canvas-catalog-probe", time.Now())
	if err := os.MkdirAll(filepath.Join(home, "session-state", "e"), 0o700); err != nil { // a session with no events yet
		t.Fatal(err)
	}

	got := CopilotSessionFiles(mission, start)
	if len(got) != 2 || filepath.Base(filepath.Dir(got[0])) != "a" || filepath.Base(filepath.Dir(got[1])) != "b" {
		t.Fatalf("expected this folder's sessions since the start, got %v", got)
	}
}

func TestDiscoverTranscriptsCleansAndRedactsACopilotSession(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := t.TempDir()
	p := filepath.Join(dir, "events.jsonl")
	if err := os.WriteFile(p, []byte(copilotSession(home+"/m001")), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := DiscoverTranscripts(dir, []string{"copilot:copilot-events-jsonl:" + p}, time.Time{})
	if err != nil || len(got) != 1 {
		t.Fatalf("unexpected discovery: %v %+v", err, got)
	}
	c := got[0]
	if c.Agent != "copilot-cli" || c.Summary.LineCount != 5 || c.Summary.OriginalLines != 11 {
		t.Fatalf("unexpected candidate: %s %+v", c.Agent, c.Summary)
	}
	if strings.Contains(c.Redacted, home) || !strings.Contains(c.Redacted, `"cwd":"~/m001"`) {
		t.Fatalf("expected the home folder shown as ~, got:\n%s", c.Redacted)
	}
}

// A session file can also hold an earlier conversation in the same folder (an attempt before `aisdlc start`, another
// environment): only what follows the session's start is shown and uploaded.
func TestDiscoverTranscriptsLeavesOutEntriesBeforeTheSession(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "events.jsonl")
	lines := strings.Join([]string{
		`{"type":"user.message","timestamp":"2026-11-06T10:00:00Z","data":{"content":"an earlier attempt's prompt"}}`,
		`{"type":"user.message","timestamp":"2026-11-07T08:50:00.123Z","data":{"content":"fix the issue in MISSION.md"}}`,
		`{"type":"assistant.message","timestamp":"2026-11-07T08:51:00Z","data":{"content":"Reading it."}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(p, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	since := time.Date(2026, 11, 7, 8, 47, 11, 0, time.UTC)
	got, err := DiscoverTranscripts(dir, []string{"copilot:copilot-events-jsonl:" + p}, since)
	if err != nil || len(got) != 1 {
		t.Fatalf("got %v, %v", got, err)
	}
	if strings.Contains(got[0].Redacted, "earlier attempt") || !strings.Contains(got[0].Redacted, "fix the issue") {
		t.Fatalf("kept the wrong entries:\n%s", got[0].Redacted)
	}
	if got[0].Summary.DroppedEntries["before this session"] != 1 {
		t.Fatalf("dropped = %v", got[0].Summary.DroppedEntries)
	}
}
