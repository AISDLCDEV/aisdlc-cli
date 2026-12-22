package redact

import (
	"encoding/json"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRedactTextRemovesSecrets(t *testing.T) {
	raw := strings.Join([]string{
		`{"event":"user","text":"Here is my key sk-ant-api03-1234567890abcdef123456"}`,
		`{"event":"tool","text":"export GITHUB_TOKEN=ghp_` + "1234567890abcdefghij1234567890" + `"}`,
		`{"event":"env","text":"Authorization: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9"}`,
		`{"event":"cfg","text":"api_key=supersecretvalue987654"}`,
	}, "\n")

	redacted, summary := RedactText(raw)
	if strings.Contains(redacted, "sk-ant-api03") {
		t.Fatalf("expected Anthropic key to be redacted, got: %s", redacted)
	}
	if strings.Contains(redacted, "ghp_1234567890") {
		t.Fatalf("expected GitHub token to be redacted, got: %s", redacted)
	}
	if strings.Contains(redacted, "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9") {
		t.Fatalf("expected Bearer token to be redacted, got: %s", redacted)
	}
	if strings.Contains(redacted, "supersecretvalue987654") {
		t.Fatalf("expected api_key value to be redacted, got: %s", redacted)
	}
	if summary.TotalReplaced < 4 {
		t.Fatalf("expected at least 4 replacements, got %d", summary.TotalReplaced)
	}
	if summary.LineCount != 4 {
		t.Fatalf("expected 4 lines, got %d", summary.LineCount)
	}
}

func TestDiscoverTranscripts(t *testing.T) {
	dir := t.TempDir()
	tDir := filepath.Join(dir, ".aisdlc", "transcripts")
	if err := os.MkdirAll(tDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sample := filepath.Join(tDir, "claude-session.jsonl")
	if err := os.WriteFile(sample, []byte(`{"role":"user","text":"token sk-proj-1234567890abcdef1234"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	candidates, err := DiscoverTranscripts(dir, nil, time.Time{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(candidates) != 1 {
		t.Fatalf("expected 1 transcript candidate, got %d", len(candidates))
	}
	if candidates[0].Agent != "claude-code" || candidates[0].Format != "claude-code-jsonl" {
		t.Fatalf("unexpected agent/format: %+v", candidates[0])
	}
	if strings.Contains(candidates[0].Redacted, "sk-proj-1234567890abcdef1234") {
		t.Fatalf("expected secret to be redacted in discovered candidate")
	}
}

func TestClaudeCodeSessionFilesReadsOnlyThisFoldersSessionsSinceTheStart(t *testing.T) {
	claude := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claude)
	mission := "/work/m001-pilot.java-spring"
	start := time.Now().Add(-time.Hour)

	project := filepath.Join(claude, "projects", "-work-m001-pilot-java-spring")
	other := filepath.Join(claude, "projects", "-work-something-else")
	for _, d := range []string{project, other} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p string, mod time.Time) {
		if err := os.WriteFile(p, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(project, "new.jsonl"), time.Now())
	write(filepath.Join(project, "before-start.jsonl"), start.Add(-time.Hour))
	write(filepath.Join(project, "notes.txt"), time.Now())
	write(filepath.Join(other, "elsewhere.jsonl"), time.Now())

	got := ClaudeCodeSessionFiles(mission, start)
	if len(got) != 1 || filepath.Base(got[0]) != "new.jsonl" {
		t.Fatalf("expected only this folder's session since the start, got %v", got)
	}
}

func TestRedactTextRemovesPersonalDataAndListsEachFinding(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	raw := strings.Join([]string{
		`{"type":"user","cwd":"` + home + `/m001","message":"commit as Ana <ana.learner@gmail.com>"}`,
		`{"type":"assistant","message":"mail ops@meridian-market.example; Co-Authored-By: noreply@anthropic.com; react@18.3.1"}`,
		`{"type":"session-owner","accountUuid":"5e1f0a27-9c3b","organizationUuid":"7a6d2c90-1e84"}`,
		`{"type":"user","message":"curl -H 'Authorization: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9'"}`, // gitleaks:allow (made-up token)
	}, "\n")

	redacted, s := RedactText(raw)
	for _, leaked := range []string{home, "ana.learner@gmail.com", "5e1f0a27-9c3b", "7a6d2c90-1e84", "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9"} {
		if strings.Contains(redacted, leaked) {
			t.Fatalf("expected %q redacted, got: %s", leaked, redacted)
		}
	}
	for _, kept := range []string{`"cwd":"~/m001"`, "ops@meridian-market.example", "noreply@anthropic.com", "react@18.3.1"} {
		if !strings.Contains(redacted, kept) {
			t.Fatalf("expected %q kept, got: %s", kept, redacted)
		}
	}
	if s.TotalReplaced != 1 || s.CountsByRule["email"] != 1 || s.CountsByRule["account-id"] != 2 || s.CountsByRule["home-folder"] != 1 {
		t.Fatalf("unexpected counts: secrets=%d %v", s.TotalReplaced, s.CountsByRule)
	}
	want := []Finding{{Line: 1, Rule: "email", Masked: "an***@gmail.com"}, {Line: 4, Rule: "bearer-token", Masked: "Bearer … (43 chars)"}}
	if len(s.Findings) != len(want) || s.Findings[0] != want[0] || s.Findings[1] != want[1] {
		t.Fatalf("unexpected findings: %+v", s.Findings)
	}
}

func TestDiscoverTranscriptsUploadsOnlyTheClaudeCodeConversation(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "session.jsonl")
	raw := strings.Join([]string{
		`{"type":"mode","mode":"normal"}`,
		`{"type":"user","message":{"role":"user","content":"fix the export"}}`,
		`{"type":"api-request","body":"system prompt and tools"}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"Bash","input":{"command":"aisdlc ask \"which key?\""}}]}}`,
		`{"type":"session-owner","accountUuid":"5e1f0a27"}`,
		`not json`,
		`{"type":"system","subtype":"compact"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(p, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := DiscoverTranscripts(dir, []string{"claude-code:claude-code-jsonl:" + p}, time.Time{})
	if err != nil || len(got) != 1 {
		t.Fatalf("unexpected discovery: %v %+v", err, got)
	}
	c := got[0]
	if c.Summary.LineCount != 3 || c.Summary.OriginalLines != 7 || c.Summary.OriginalBytes != len(raw) {
		t.Fatalf("expected 3 of 7 lines kept, got %+v", c.Summary)
	}
	if strings.Contains(c.Redacted, "api-request") || strings.Contains(c.Redacted, "5e1f0a27") || !strings.Contains(c.Redacted, "aisdlc ask") {
		t.Fatalf("expected only the conversation, got: %s", c.Redacted)
	}
	wantDropped := map[string]int{"mode": 1, "api-request": 1, "session-owner": 1, "unreadable": 1}
	for k, v := range wantDropped {
		if c.Summary.DroppedEntries[k] != v {
			t.Fatalf("unexpected dropped entries: %v", c.Summary.DroppedEntries)
		}
	}
}

func TestRedactTextReadsEscapedTextAndHidesTheMachinesNames(t *testing.T) {
	who, _ := user.Current()
	host, _ := os.Hostname()
	if who == nil || len(who.Username) < 4 || len(host) < 4 {
		t.Skip("user or host name too short to redact")
	}
	raw := `{"output":"@router.post\n@pytest.fixture\n\n+@pytest.mark.parametrize; brew icu4c@79--79.1.arm64_tahoe.bottle; mail ana.learner@gmail.com\nCommitter: Ana \u003cana.l@gmail.com\u003e\n-rw-r--r--  1 ` +
		who.Username + `  staff  425 README.md\nbuilt on ` + host + `"}`
	redacted, s := RedactText(raw)
	if strings.Contains(redacted, "ana.learner@gmail.com") || !strings.Contains(redacted, `\n@pytest.fixture`) || !strings.Contains(redacted, `+@pytest.mark.parametrize`) {
		t.Fatalf("expected only the real address redacted, got: %s", redacted)
	}
	if !json.Valid([]byte(redacted)) || !strings.Contains(redacted, `\u003c[REDACTED_EMAIL]\u003e`) {
		t.Fatalf("expected valid JSON with the escaped address redacted, got: %s", redacted)
	}
	if s.CountsByRule["email"] != 2 || len(s.Findings) != 2 {
		t.Fatalf("expected one email finding, got %v %+v", s.CountsByRule, s.Findings)
	}
	if strings.Contains(redacted, " "+who.Username+" ") || strings.Contains(redacted, host) || s.CountsByRule["user-name"] != 1 || s.CountsByRule["host-name"] != 1 {
		t.Fatalf("expected user and host names redacted, got: %s %v", redacted, s.CountsByRule)
	}
}
