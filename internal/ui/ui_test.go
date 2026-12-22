package ui

import (
	"bytes"
	"strings"
	"testing"
)

func TestPlainHasNoColourAndDoesNotWrap(t *testing.T) {
	var b bytes.Buffer
	p := Plain(&b)
	long := strings.Repeat("word ", 40)
	p.Title("Title", "sub")
	p.Para(long + "`aisdlc consent`")
	p.Success("done")
	if strings.Contains(b.String(), "\x1b[") {
		t.Fatalf("colour in plain output: %q", b.String())
	}
	if !strings.Contains(b.String(), "  "+long+"`aisdlc consent`\n") {
		t.Fatalf("plain text should be one line, backticks kept:\n%s", b.String())
	}
	if !strings.HasPrefix(b.String(), "◆ Title\n  sub\n\n") || !strings.Contains(b.String(), "  ✓ done\n") {
		t.Fatalf("layout:\n%s", b.String())
	}
}

func TestWrapKeepsWidthPathsAndCommands(t *testing.T) {
	var b bytes.Buffer
	p := New(&b, true, 40)
	path := "/a/very/long/path/that/is/longer/than/the/line/itself.jsonl"
	p.Para("Read the file at " + path + " and then run `aisdlc submit --transcript x` again now")
	lines := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
	found := false
	for _, l := range lines {
		plain := ansiCode.ReplaceAllString(l, "")
		if visible(l) > 40 && !strings.Contains(plain, path) {
			t.Fatalf("line wider than 40: %q", plain)
		}
		if strings.Contains(plain, "aisdlc submit --transcript x") {
			found = true
		}
		if strings.Contains(plain, path) && strings.TrimSpace(plain) != path {
			t.Fatalf("a long path goes on a line of its own: %q", plain)
		}
	}
	if !found || strings.Contains(b.String(), "`") {
		t.Fatalf("a command is styled and kept on one line:\n%s", b.String())
	}
}

func TestBlankNeverDoubles(t *testing.T) {
	var b bytes.Buffer
	p := Plain(&b)
	p.Blank() // nothing written yet: no leading empty line
	p.Line("a")
	p.Blank()
	p.Blank()
	p.Section("S")
	if b.String() != "a\n\nS\n" {
		t.Fatalf("got %q", b.String())
	}
}

func TestPretty(t *testing.T) {
	if c, w := Pretty(true, map[string]string{"TERM": "xterm"}, 120); !c || w != 118 {
		t.Fatalf("terminal: %v %d", c, w)
	}
	if c, w := Pretty(true, map[string]string{"TERM": "xterm"}, 0); !c || w != 78 {
		t.Fatalf("unknown width: %v %d", c, w)
	}
	for _, env := range []map[string]string{{"NO_COLOR": "1", "TERM": "xterm"}, {"TERM": "dumb"}} {
		if c, w := Pretty(true, env, 100); c || w != 0 {
			t.Fatalf("%v: %v %d", env, c, w)
		}
	}
	if c, _ := Pretty(false, map[string]string{"TERM": "xterm"}, 0); c {
		t.Fatal("piped output is plain")
	}
	if c, _ := Pretty(false, map[string]string{"FORCE_COLOR": "1", "TERM": "xterm"}, 0); !c {
		t.Fatal("FORCE_COLOR")
	}
}
