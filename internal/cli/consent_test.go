package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/aisdlcdev/aisdlc-cli/internal/api"
	"github.com/aisdlcdev/aisdlc-cli/internal/config"
)

var (
	human = EnvOptions{Env: map[string]string{}, StdinIsTTY: true, StdoutIsTTY: true}
	// A coding agent running the CLI: its env var set and no terminal
	agentRun = EnvOptions{Env: map[string]string{"CLAUDECODE": "1"}, StdinIsTTY: false, StdoutIsTTY: false}
)

// consentFixture is a fake API for start and submit, a logged-in user and an isolated Claude Code config directory.
type consentFixture struct {
	t         *testing.T
	claudeDir string
	submitted *api.CreateSubmissionRequest
	starts    int // sessions the fake API created
}

func newConsentFixture(t *testing.T) *consentFixture {
	t.Helper()
	t.Setenv("AISDLC_CONFIG_DIR", t.TempDir())
	claudeDir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)
	bundleBytes, bundleSHA, baseSHA := createRealGitBundle(t)
	f := &consentFixture{t: t, claudeDir: claudeDir}

	mux := http.NewServeMux()
	var serverURL string
	mux.HandleFunc("/v1/auth/dev-login", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token": "tok", "user": map[string]any{"id": "u1", "email": "learner@example.com", "name": "L"},
		})
	})
	mux.HandleFunc("/v1/sessions/start", func(w http.ResponseWriter, r *http.Request) {
		f.starts++
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session_id": "sess-001", "instance_id": "m000.fintech.java-spring.intermediate@0.1.0",
			"mission_id": "m000", "stack": "java-spring", "level": "intermediate", "skin": "enterprise",
			"mode": "practice", "base_commit": baseSHA,
			// Before the transcripts the tests write, so they count as this session's
			"started_at": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339),
			"bundle":     map[string]any{"url": serverURL + "/bundle", "sha256": bundleSHA, "expires_at": "2099-01-01T00:00:00Z"},
			"image_pull": nil, // an environment without a learner registry
			"briefing":   testBriefing("Fix it."),
		})
	})
	mux.HandleFunc("/bundle", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-SHA256", bundleSHA)
		_, _ = w.Write(bundleBytes)
	})
	mux.HandleFunc("/v1/submissions", func(w http.ResponseWriter, r *http.Request) {
		var req api.CreateSubmissionRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.submitted = &req
		_ = json.NewEncoder(w).Encode(map[string]any{"submission_id": "sub-1", "job_id": "job-1", "status": "queued"})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	serverURL = srv.URL

	f.run([]string{"login", "--api-url", srv.URL, "--dev-email", "learner@example.com"}, "", human)
	return f
}

func (f *consentFixture) run(args []string, stdin string, env EnvOptions) (string, string, int) {
	f.t.Helper()
	var out, errBuf bytes.Buffer
	code := RunWithEnv(args, strings.NewReader(stdin), &out, &errBuf, env)
	return out.String(), errBuf.String(), code
}

// start begins a mission in a new folder and fills in SOLUTION.md, so it can be submitted.
func (f *consentFixture) start(stdin string, env EnvOptions, extra ...string) (string, string) {
	f.t.Helper()
	dir := filepath.Join(f.t.TempDir(), "m000-java-spring")
	out, errText, code := f.run(append([]string{"start", "m000", "--stack", "java-spring", "--dir", dir}, extra...), stdin, env)
	if code != 0 {
		f.t.Fatalf("start failed: %s", errText)
	}
	if err := os.WriteFile(filepath.Join(dir, "SOLUTION.md"), []byte("# Solution\nRoot cause: an unpaged query.\n"), 0o644); err != nil {
		f.t.Fatal(err)
	}
	return dir, out
}

// claudeSession writes a Claude Code session transcript where Claude Code keeps sessions run in dir.
func (f *consentFixture) claudeSession(dir string) string {
	f.t.Helper()
	project := filepath.Join(f.claudeDir, "projects", regexp.MustCompile(`[^A-Za-z0-9]`).ReplaceAllString(dir, "-"))
	if err := os.MkdirAll(project, 0o755); err != nil {
		f.t.Fatal(err)
	}
	p := filepath.Join(project, "3f2c.jsonl")
	line := `{"type":"user","message":"use key sk-ant-api03-secretkey1234567890 and fix ReportService"}` + "\n"
	if err := os.WriteFile(p, []byte(line), 0o600); err != nil {
		f.t.Fatal(err)
	}
	return p
}

func consent(t *testing.T, dir string) *bool {
	t.Helper()
	st, err := config.LoadSessionState(dir)
	if err != nil {
		t.Fatal(err)
	}
	return st.TranscriptConsent
}

func TestStartAsksForTranscriptConsentOnceAndStoresIt(t *testing.T) {
	f := newConsentFixture(t)

	dir, out := f.start("y\n", human)
	if c := consent(t, dir); c == nil || !*c {
		t.Fatalf("expected consent stored as yes, got %v", c)
	}
	if !strings.Contains(out, "personal details (email addresses, your user name and home") ||
		!strings.Contains(out, ".aisdlc/transcripts/") || !strings.Contains(out, "will be uploaded") {
		t.Fatalf("start must explain what is uploaded before asking: %s", out)
	}

	dir, _ = f.start("\n", human) // default is no
	if c := consent(t, dir); c == nil || *c {
		t.Fatalf("expected consent stored as no, got %v", c)
	}

	// Nobody at the terminal: not asked, not decided
	dir, out = f.start("", agentRun)
	if consent(t, dir) != nil || !strings.Contains(out, "run `aisdlc consent`") {
		t.Fatalf("expected consent left undecided with a pointer to `aisdlc consent`: %s", out)
	}
}

func TestOnlyTheLearnerCanConsent(t *testing.T) {
	f := newConsentFixture(t)
	dir, _ := f.start("", agentRun)

	if _, errText, code := f.run([]string{"consent", "--yes", "--dir", dir}, "", agentRun); code == 0 ||
		!strings.Contains(errText, "must come from you") {
		t.Fatalf("an agent must not record consent: code=%d err=%s", code, errText)
	}
	if consent(t, dir) != nil {
		t.Fatal("consent must stay undecided")
	}
	if _, _, code := f.run([]string{"consent", "--no", "--dir", dir}, "", agentRun); code != 0 || *consent(t, dir) {
		t.Fatal("an agent may record no")
	}
	if _, _, code := f.run([]string{"consent", "--dir", dir}, "yes\n", human); code != 0 || !*consent(t, dir) {
		t.Fatal("the learner can change the answer at the terminal")
	}
	if _, errText, code := f.run([]string{"start", "m000", "--stack", "java-spring", "--dir", filepath.Join(t.TempDir(), "x"),
		"--consent-transcripts"}, "", agentRun); code == 0 || !strings.Contains(errText, "must come from you") {
		t.Fatalf("an agent must not consent through start: %s", errText)
	}
}

func TestSubmitByTheAgentUploadsTheSessionTranscriptWithStoredConsent(t *testing.T) {
	f := newConsentFixture(t)
	dir, _ := f.start("y\n", human)
	f.claudeSession(dir)

	out, errText, code := f.run([]string{"submit", "--dir", dir}, "", agentRun)
	if code != 0 {
		t.Fatalf("submit failed: %s", errText)
	}
	if f.submitted == nil || len(f.submitted.Transcripts) != 1 {
		t.Fatalf("expected the Claude Code session uploaded, got %+v", f.submitted)
	}
	up := f.submitted.Transcripts[0]
	if up.Agent != "claude-code" || !up.Consent || !up.RedactionPreviewed || strings.Contains(up.Content, "sk-ant-api03-secretkey") {
		t.Fatalf("expected a consented, redacted claude-code upload, got %+v", up)
	}
	preview, err := os.ReadFile(filepath.Join(dir, ".aisdlc", "transcript-preview.txt"))
	if err != nil || !strings.Contains(string(preview), "Transcript redaction preview") || !strings.Contains(out, "transcript-preview.txt") {
		t.Fatalf("expected the redaction preview saved in the mission folder: %v / %s", err, out)
	}
	// The preview lists each secret by line and points at the exact file uploaded
	saved := filepath.Join(dir, ".aisdlc", "transcripts-redacted", "3f2c.jsonl")
	if !strings.Contains(string(preview), "line 1 ") || !strings.Contains(string(preview), "openai-or-anthropic-key") ||
		!strings.Contains(string(preview), saved) || strings.Contains(string(preview), "sk-ant-api03-secretkey") {
		t.Fatalf("expected each redaction listed and the uploaded copy named: %s", preview)
	}
	if b, err := os.ReadFile(saved); err != nil || string(b) != up.Content {
		t.Fatalf("expected the saved copy to be exactly what was uploaded: %v", err)
	}
}

func TestSubmitWithoutConsentNeverUploadsAndNeverBlocks(t *testing.T) {
	f := newConsentFixture(t)

	// Undecided and nobody to ask: submitted without the transcript
	dir, _ := f.start("", agentRun)
	f.claudeSession(dir)
	out, errText, code := f.run([]string{"submit", "--dir", dir}, "", agentRun)
	if code != 0 || f.submitted == nil || len(f.submitted.Transcripts) != 0 || !strings.Contains(out, "no consent recorded") {
		t.Fatalf("expected submit without transcripts: code=%d out=%s err=%s", code, out, errText)
	}

	// Declined at start: the session is not even read
	f.submitted = nil
	dir, _ = f.start("n\n", human)
	f.claudeSession(dir)
	out, _, code = f.run([]string{"submit", "--dir", dir}, "", agentRun)
	if code != 0 || len(f.submitted.Transcripts) != 0 || strings.Contains(out, "Transcript redaction preview") ||
		!strings.Contains(out, "as you chose") {
		t.Fatalf("expected no transcript read or uploaded after a no: %s", out)
	}
}

func TestSubmitUploadsAChatAddedByHandAndExplainsHowWhenNoneIsFound(t *testing.T) {
	f := newConsentFixture(t)
	dir, _ := f.start("y\n", human)

	out, errText, code := f.run([]string{"submit", "--dir", dir}, "", agentRun)
	if code != 0 {
		t.Fatalf("submit failed: %s", errText)
	}
	if !strings.Contains(out, "can't score or coach it") || !strings.Contains(out, ".aisdlc/transcripts/") || !strings.Contains(out, "## User") {
		t.Fatalf("expected the benefit and how to add a chat by hand, got: %s", out)
	}

	chat := "## User\nFind why the export is slow.\n\n## Assistant\nIt loads every row at once.\n"
	if err := os.MkdirAll(filepath.Join(dir, ".aisdlc", "transcripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".aisdlc", "transcripts", "aider-chat.md"), []byte(chat), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, errText, code = f.run([]string{"submit", "--dir", dir, "--consent-transcripts"}, "", human); code != 0 {
		t.Fatalf("submit failed: %s", errText)
	}
	if f.submitted == nil || len(f.submitted.Transcripts) != 1 {
		t.Fatalf("expected the hand-added chat uploaded, got %+v", f.submitted)
	}
	if up := f.submitted.Transcripts[0]; up.Agent != "other" || up.Format != "markdown" || up.Content != chat {
		t.Fatalf("expected an other/markdown upload of the chat, got %+v", up)
	}
}

func TestBenchmarkSubmitStopsWithoutATranscript(t *testing.T) {
	f := newConsentFixture(t)
	dir, _ := f.start("n\n", human)
	state, err := config.LoadSessionState(dir)
	if err != nil {
		t.Fatal(err)
	}
	state.Mode = "benchmark"
	if err := config.SaveSessionState(dir, state); err != nil {
		t.Fatal(err)
	}
	_, errText, code := f.run([]string{"submit", "--dir", dir}, "", human)
	if code == 0 || !strings.Contains(errText, "benchmark submissions need your coding agent's transcript") {
		t.Fatalf("expected the Benchmark submit to stop for want of a transcript, got code %d: %s", code, errText)
	}
	if f.submitted != nil {
		t.Fatalf("expected nothing uploaded, got %+v", f.submitted)
	}
}

func TestStartAgainInTheSameFolderCreatesNoSessionAndKeepsTheWork(t *testing.T) {
	f := newConsentFixture(t)
	dir, _ := f.start("n\n", human) // start also wrote SOLUTION.md: the learner's work
	_, errText, code := f.run([]string{"start", "m000", "--stack", "java-spring", "--dir", dir}, "n\n", human)
	if code == 0 || !strings.Contains(errText, "already holds") {
		t.Fatalf("expected a repeated start to be refused, got code %d: %s", code, errText)
	}
	if f.starts != 1 {
		t.Fatalf("expected one session, the API created %d", f.starts)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "SOLUTION.md")); !strings.Contains(string(b), "Root cause: an unpaged query.") {
		t.Fatalf("expected the work kept, got %q", b)
	}
}

func TestStartRefusesAFolderThatIsNotEmpty(t *testing.T) {
	f := newConsentFixture(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, errText, code := f.run([]string{"start", "m000", "--stack", "java-spring", "--dir", dir}, "n\n", human)
	if code == 0 || !strings.Contains(errText, "is not empty") || f.starts != 0 {
		t.Fatalf("expected an empty-folder refusal and no session, got code %d, %d sessions: %s", code, f.starts, errText)
	}
}

// answerReader answers the consent prompt and records how many sessions existed when the learner answered.
type answerReader struct {
	f              *consentFixture
	answer         *strings.Reader
	startsAtPrompt int
	read           bool
}

func (r *answerReader) Read(p []byte) (int, error) {
	if !r.read {
		r.read, r.startsAtPrompt = true, r.f.starts
	}
	return r.answer.Read(p)
}

func TestConsentIsAskedBeforeTheSessionIsCreated(t *testing.T) {
	f := newConsentFixture(t)
	dir := filepath.Join(t.TempDir(), "m000")
	in := &answerReader{f: f, answer: strings.NewReader("y\n"), startsAtPrompt: -1}
	var out, errBuf bytes.Buffer
	if code := RunWithEnv([]string{"start", "m000", "--stack", "java-spring", "--dir", dir}, in, &out, &errBuf, human); code != 0 {
		t.Fatalf("start failed: %s", errBuf.String())
	}
	// Ctrl-C at the prompt must not leave a session behind: none exists yet when the question is answered
	if !in.read || in.startsAtPrompt != 0 || f.starts != 1 {
		t.Fatalf("expected the question answered before any session (read %v, sessions then %d, now %d)", in.read, in.startsAtPrompt, f.starts)
	}
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	if err := runGit(dir, append([]string{"-c", "user.email=learner@example.com", "-c", "user.name=L"}, args...)...); err != nil {
		t.Fatal(err)
	}
}

// Production, 0.5.1: a solution committed in part imported a new file that was never added, so the patch (base..HEAD)
// left it out and the service did not start in the evaluator. Untracked files now stop the submit; the patch is the
// working tree, so uncommitted edits next to commits go up too.
func TestSubmitStopsOnUntrackedFilesAndSendsTheWorkingTree(t *testing.T) {
	f := newConsentFixture(t)
	dir, _ := f.start("n\n", human)
	write := func(rel, text string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("service.py", "from paging import pages\n")
	gitIn(t, dir, "add", "service.py", "SOLUTION.md")
	gitIn(t, dir, "commit", "-q", "-m", "fix")
	write("paging.py", "def pages(): ...\n")                                               // new, never added
	write(".claude/settings.local.json", "{}\n")                                           // the agent's own settings
	write("SOLUTION.md", "# Solution\nRoot cause: an unpaged query.\nUncommitted note.\n") // edited after the commit

	_, errText, code := f.run([]string{"submit", "--dir", dir}, "", agentRun)
	if code == 0 || f.submitted != nil || !strings.Contains(errText, "paging.py") ||
		strings.Contains(errText, ".claude") || !strings.Contains(errText, "git add") {
		t.Fatalf("expected the submit stopped naming only paging.py: code=%d err=%s", code, errText)
	}

	gitIn(t, dir, "add", "paging.py")
	if _, errText, code = f.run([]string{"submit", "--dir", dir}, "", agentRun); code != 0 {
		t.Fatalf("submit failed after git add: %s", errText)
	}
	patch := f.submitted.Patch
	for _, want := range []string{"b/paging.py", "b/service.py", "Uncommitted note."} {
		if !strings.Contains(patch, want) {
			t.Fatalf("expected %q in the patch:\n%s", want, patch)
		}
	}
	if strings.Contains(patch, ".claude/") {
		t.Fatalf("the agent's settings must not go up:\n%s", patch)
	}
}
