package redact

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// cursorSession is shaped like a Cursor agent transcript (`agent-transcripts/<id>/<id>.jsonl`).
const cursorSession = `{"role":"user","message":{"content":[{"type":"text","text":"<timestamp>Friday, Nov 6, 2026, 11:29 AM (UTC+5:30)</timestamp>\n<user_query>\nsolve MISSION.md\n</user_query>"}]}}
{"role":"assistant","message":{"content":[{"type":"text","text":"Reading the mission."},{"type":"tool_use","name":"Shell","input":{"command":"aisdlc ask \"UTC or the account timezone?\""}}]}}
{"type":"turn_ended","status":"success"}
`

func TestCursorSessionFilesReadsOnlyThisFoldersChatsSinceTheStart(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	mission := "/work/m001-pilot-ts-node"
	start := time.Now().Add(-time.Hour)
	write := func(project, id string, mod time.Time) {
		dir := filepath.Join(home, ".cursor", "projects", project, "agent-transcripts", id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, id+".jsonl")
		if err := os.WriteFile(p, []byte(cursorSession), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	write("work-m001-pilot-ts-node", "a", time.Now())
	write("work-m001-pilot-ts-node", "old", start.Add(-time.Hour))
	write("work-m001-pilot-ts-node-2", "b", time.Now())

	got := CursorSessionFiles(mission, start)
	if len(got) != 1 || filepath.Base(got[0]) != "a.jsonl" {
		t.Fatalf("expected this folder's chat since the start, got %v", got)
	}
}

func TestDiscoverTranscriptsUploadsOnlyTheCursorConversation(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.jsonl")
	if err := os.WriteFile(p, []byte(cursorSession), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := DiscoverTranscripts(dir, []string{"cursor:cursor-jsonl:" + p}, time.Time{})
	if err != nil || len(got) != 1 {
		t.Fatalf("unexpected discovery: %v %+v", err, got)
	}
	c := got[0]
	if c.Agent != "cursor" || c.Summary.LineCount != 2 || c.Summary.DroppedEntries["turn_ended"] != 1 || strings.Contains(c.Redacted, "turn_ended") {
		t.Fatalf("expected the two conversation lines, got %+v:\n%s", c.Summary, c.Redacted)
	}
}
