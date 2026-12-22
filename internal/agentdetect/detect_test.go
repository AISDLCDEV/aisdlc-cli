package agentdetect

import (
	"reflect"
	"testing"
)

func TestDetectHumanInteractiveTTY(t *testing.T) {
	res := Detect(map[string]string{}, true, true)
	if res.AskedBy != "human" {
		t.Fatalf("expected asked_by=human, got %q", res.AskedBy)
	}
	if len(res.Signals) != 0 {
		t.Fatalf("expected empty signals, got %v", res.Signals)
	}
}

func TestDetectClaudeCodeChildSession(t *testing.T) {
	res := Detect(map[string]string{
		"CLAUDE_CODE_CHILD_SESSION": "1",
	}, false, false)
	if res.AskedBy != "agent" {
		t.Fatalf("expected asked_by=agent, got %q", res.AskedBy)
	}
	want := []string{"agent-env-var", "no-tty"}
	if !reflect.DeepEqual(res.Signals, want) {
		t.Fatalf("expected signals=%v, got %v", want, res.Signals)
	}
}

func TestDetectNonTTYOnly(t *testing.T) {
	res := Detect(map[string]string{}, false, true)
	if res.AskedBy != "agent" {
		t.Fatalf("expected asked_by=agent on non-TTY stdin, got %q", res.AskedBy)
	}
	want := []string{"no-tty"}
	if !reflect.DeepEqual(res.Signals, want) {
		t.Fatalf("expected signals=%v, got %v", want, res.Signals)
	}
}

func TestDetectCodexToolCommand(t *testing.T) {
	got := Detect(map[string]string{"CODEX_THREAD_ID": "01a1ad85"}, true, true)
	if got.AskedBy != "agent" || len(got.Signals) != 1 || got.Signals[0] != "agent-env-var" {
		t.Fatalf("expected a Codex tool command labelled agent, got %+v", got)
	}
}

func TestDetectOpenCodeShellCommand(t *testing.T) {
	for _, env := range []map[string]string{{"OPENCODE": "1"}, {"AI_AGENT": "opencode"}} {
		got := Detect(env, true, true)
		if got.AskedBy != "agent" || len(got.Signals) != 1 || got.Signals[0] != "agent-env-var" {
			t.Fatalf("expected an OpenCode shell command labelled agent, got %+v for %v", got, env)
		}
	}
}
