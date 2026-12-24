package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aisdlcdev/aisdlc-cli/internal/api"
	"github.com/aisdlcdev/aisdlc-cli/internal/config"
	"github.com/aisdlcdev/aisdlc-cli/internal/ui"
)

func createRealGitBundle(t *testing.T) ([]byte, string, string) {
	t.Helper()
	srcRepo := filepath.Join(t.TempDir(), "src-repo")
	if err := os.MkdirAll(srcRepo, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = srcRepo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q")
	run("config", "user.email", "forge@aisdlc.dev")
	run("config", "user.name", "Forge")
	if err := os.WriteFile(filepath.Join(srcRepo, "ReportService.java"), []byte("public class ReportService {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcRepo, "docker-compose.yml"), []byte(testCompose), 0o644); err != nil {
		t.Fatal(err)
	}
	// Learner repositories commit .aisdlc/.gitignore, the folder start also writes into
	if err := os.MkdirAll(filepath.Join(srcRepo, ".aisdlc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcRepo, ".aisdlc", ".gitignore"), []byte("*\n!.gitignore\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcRepo, "SOLUTION.md"), []byte("# Solution\n\n"+SolutionTemplateMarker+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "ReportService.java", ".aisdlc/.gitignore", "SOLUTION.md", "docker-compose.yml")
	run("commit", "-q", "-m", "Initial base commit")
	baseSHA := run("rev-parse", "HEAD")

	bundlePath := filepath.Join(t.TempDir(), "learner.bundle")
	run("bundle", "create", bundlePath, "--all")
	bundleBytes, err := os.ReadFile(bundlePath)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(bundleBytes)
	return bundleBytes, hex.EncodeToString(sum[:]), baseSHA
}

func TestFullCLILifecycle(t *testing.T) {
	cfgDir := t.TempDir()
	t.Setenv("AISDLC_CONFIG_DIR", cfgDir)
	var logins []string
	stubDockerLogin(t, func(registry, username, password string) error {
		logins = append(logins, registry+" "+username+" "+password)
		return nil
	})

	bundleBytes, bundleSHA, baseSHA := createRealGitBundle(t)

	var recordedAsks []api.AskRequest
	var recordedSub api.CreateSubmissionRequest
	debriefPosted := false

	mux := http.NewServeMux()
	var serverURL string

	mux.HandleFunc("/v1/auth/dev-login", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token": "test-bearer-token-123",
			"user": map[string]any{
				"id":    "550e8400-e29b-41d4-a716-446655440000",
				"email": "learner@example.com",
				"name":  "Test Learner",
			},
		})
	})

	mux.HandleFunc("/v1/sessions/start", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-bearer-token-123" {
			http.Error(w, `{"detail":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session_id":  "sess-001",
			"instance_id": "m000.fintech.java-spring.intermediate@0.1.0",
			"mission_id":  "m000",
			"stack":       "java-spring",
			"level":       "intermediate",
			"skin":        "enterprise",
			"mode":        "practice",
			"base_commit": baseSHA,
			"started_at":  "2026-10-16T10:00:00Z",
			"bundle": map[string]any{
				"url":        serverURL + "/v1/bundles/signed-tok/learner.bundle",
				"sha256":     bundleSHA,
				"expires_at": "2026-10-16T11:00:00Z",
			},
			"image_pull": map[string]any{
				"registry":   "acr.example",
				"username":   "learner-sess-001",
				"password":   "pull-secret-1",
				"expires_at": "2026-10-30T10:00:00Z",
				"rewrite":    map[string]any{"from": "ghcr.io/aisdlcdev/", "to": "acr.example/learner/"},
			},
			"briefing": testBriefing("Find out why and deliver a tested fix."),
		})
	})

	mux.HandleFunc("/v1/sessions/sess-001", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session":  map[string]any{"id": "sess-001"},
			"briefing": testBriefing("Find out why, deliver a tested fix, and fill in SOLUTION.md."),
		})
	})

	mux.HandleFunc("/v1/bundles/signed-tok/learner.bundle", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-SHA256", bundleSHA)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(bundleBytes)
	})

	mux.HandleFunc("/v1/sessions/sess-001/ask", func(w http.ResponseWriter, r *http.Request) {
		var req api.AskRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		recordedAsks = append(recordedAsks, req)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"qa_id":         "Q01",
			"ts":            "2026-10-16T10:05:00Z",
			"role_slot":     "product_owner",
			"persona_name":  "Sam Okafor",
			"persona_title": "Reporting Product Lead",
			"skin":          "enterprise",
			"question":      req.Question,
			"answer":        "Show report times in UTC, with the offset.",
			"asked_via":     req.AskedVia,
			"asked_by":      req.AskedBy,
		})
	})

	mux.HandleFunc("/v1/sessions/sess-001/hint", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ts":    "2026-10-16T10:06:00Z",
			"level": 1,
			"text":  "What happens if two identical requests arrive before the first transaction commits?",
		})
	})

	mux.HandleFunc("/v1/submissions", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&recordedSub)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"submission_id": "sub-123",
			"job_id":        "job-456",
			"status":        "queued",
			"submitted_at":  "2026-10-16T10:20:00Z",
			"debrief_questions": []map[string]any{
				{"number": 1, "question": "In your own words, what made the export slow in ReportService.java?"},
				{"number": 2, "question": "What happens in your change if two identical requests arrive at the same millisecond?"},
				{"number": 3, "question": "Did your coding agent suggest anything you rejected or had to correct? Why?"},
			},
		})
	})

	mux.HandleFunc("/v1/submissions/sub-123/debrief", func(w http.ResponseWriter, r *http.Request) {
		debriefPosted = true
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"submission_id": "sub-123",
			"status":        "completed",
		})
	})

	mux.HandleFunc("/v1/submissions/sub-123/report", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"schema_version": "0.1",
			"submission_id":  "sub-123",
			"headline":       map[string]any{"score": 92.0, "summary": "Strong fix."},
		})
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()
	serverURL = srv.URL

	// 1. Login
	var out, errBuf bytes.Buffer
	code := RunWithEnv(
		[]string{"login", "--api-url", srv.URL, "--dev-email", "learner@example.com"},
		strings.NewReader(""),
		&out,
		&errBuf,
		EnvOptions{Env: map[string]string{}, StdinIsTTY: true, StdoutIsTTY: true},
	)
	if code != 0 {
		t.Fatalf("login failed (code %d): %s", code, errBuf.String())
	}

	// 2. Start mission with --devcontainer
	missionDir := filepath.Join(t.TempDir(), "m000-java-spring")
	out.Reset()
	errBuf.Reset()
	code = RunWithEnv(
		[]string{"start", "m000", "--stack", "java-spring", "--dir", missionDir, "--devcontainer"},
		strings.NewReader(""),
		&out,
		&errBuf,
		EnvOptions{Env: map[string]string{}, StdinIsTTY: true, StdoutIsTTY: true},
	)
	if code != 0 {
		t.Fatalf("start failed (code %d): %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "Bundle SHA        "+bundleSHA+" (verified)") {
		t.Fatalf("expected verified bundle SHA in output: %s", out.String())
	}
	if len(logins) != 1 || logins[0] != "acr.example learner-sess-001 pull-secret-1" {
		t.Fatalf("start must sign Docker in to the learner registry once: %v", logins)
	}
	if strings.Contains(out.String(), "pull-secret-1") {
		t.Fatalf("start printed the registry password: %s", out.String())
	}
	if !strings.Contains(out.String(), "Docker signed in to acr.example until 2026-10-30T10:00:00Z") {
		t.Fatalf("expected the image sign-in line: %s", out.String())
	}
	override, err := os.ReadFile(filepath.Join(missionDir, ComposeOverride))
	if err != nil || !strings.Contains(string(override), "  provider:\n    image: acr.example/learner/example-sim@sha256:aa\n") {
		t.Fatalf("expected the compose override for the simulator (err=%v):\n%s", err, override)
	}
	// The repository's own .aisdlc/ merges with the one start writes: nothing nested, nothing shown as changed
	if _, err := os.Stat(filepath.Join(missionDir, ".aisdlc", ".aisdlc")); !os.IsNotExist(err) {
		t.Fatalf("start nested the repository's .aisdlc/ folder (err=%v)", err)
	}
	if st, err := exec.Command("git", "-C", missionDir, "status", "--porcelain").Output(); err != nil || len(st) != 0 {
		t.Fatalf("working tree not clean after start: %q (err=%v)", st, err)
	}
	if _, err := os.Stat(filepath.Join(missionDir, ".devcontainer", "devcontainer.json")); err != nil {
		t.Fatalf("expected .devcontainer/devcontainer.json to be created: %v", err)
	}
	if !strings.Contains(out.String(), "INC-0001 · Slow export") || !strings.Contains(out.String(), "MISSION.md") {
		t.Fatalf("expected briefing title and MISSION.md pointer in start output: %s", out.String())
	}
	mission, err := os.ReadFile(filepath.Join(missionDir, "MISSION.md"))
	if err != nil {
		t.Fatalf("expected MISSION.md to be written: %v", err)
	}
	for _, want := range []string{"# INC-0001 · Slow export", "## Your assignment", "Sam Okafor, Reporting Product Lead"} {
		if !strings.Contains(string(mission), want) {
			t.Fatalf("MISSION.md missing %q:\n%s", want, mission)
		}
	}
	if strings.Contains(string(mission), "## Getting started") {
		t.Fatalf("MISSION.md must not invent orientation the briefing does not have:\n%s", mission)
	}
	status, err := exec.Command("git", "-C", missionDir, "status", "--porcelain").Output()
	if err != nil || strings.Contains(string(status), "MISSION.md") {
		t.Fatalf("MISSION.md must be git-excluded (err=%v): %s", err, status)
	}

	// 2b. `aisdlc brief` re-fetches the briefing and rewrites MISSION.md
	out.Reset()
	errBuf.Reset()
	code = RunWithEnv([]string{"brief", "--dir", missionDir}, strings.NewReader(""), &out, &errBuf,
		EnvOptions{Env: map[string]string{}, StdinIsTTY: true, StdoutIsTTY: true})
	if code != 0 {
		t.Fatalf("brief failed (code %d): %s", code, errBuf.String())
	}
	mission, _ = os.ReadFile(filepath.Join(missionDir, "MISSION.md"))
	if !strings.Contains(out.String(), "fill in SOLUTION.md") || !strings.Contains(string(mission), "fill in SOLUTION.md") {
		t.Fatalf("brief should print and rewrite the latest briefing: %s", out.String())
	}

	// 3. Ask from interactive human TTY vs Claude Code child session
	out.Reset()
	errBuf.Reset()
	code = RunWithEnv(
		[]string{"ask", "Which timezone do report times use?", "--dir", missionDir},
		strings.NewReader(""),
		&out,
		&errBuf,
		EnvOptions{Env: map[string]string{}, StdinIsTTY: true, StdoutIsTTY: true},
	)
	if code != 0 {
		t.Fatalf("human ask failed: %s", errBuf.String())
	}
	if !strings.Contains(out.String(), "Sam Okafor · Reporting Product Lead\n  │ Show report times in UTC") {
		t.Fatalf("unexpected ask output: %s", out.String())
	}

	out.Reset()
	errBuf.Reset()
	code = RunWithEnv(
		[]string{"ask", "Should the export include archived rows?", "--dir", missionDir},
		strings.NewReader(""),
		&out,
		&errBuf,
		EnvOptions{
			Env:         map[string]string{"CLAUDE_CODE_CHILD_SESSION": "1"},
			StdinIsTTY:  false,
			StdoutIsTTY: false,
		},
	)
	if code != 0 {
		t.Fatalf("agent ask failed: %s", errBuf.String())
	}
	if len(recordedAsks) != 2 {
		t.Fatalf("expected 2 recorded asks, got %d", len(recordedAsks))
	}
	if recordedAsks[0].AskedBy != "human" {
		t.Fatalf("expected first ask to be human, got %+v", recordedAsks[0])
	}
	if recordedAsks[1].AskedBy != "agent" || len(recordedAsks[1].AskedBySignals) != 2 {
		t.Fatalf("expected second ask to be agent with 2 signals, got %+v", recordedAsks[1])
	}

	// 4. Request Socratic hint
	out.Reset()
	errBuf.Reset()
	code = RunWithEnv(
		[]string{"hint", "--dir", missionDir},
		strings.NewReader(""),
		&out,
		&errBuf,
		EnvOptions{Env: map[string]string{}, StdinIsTTY: true, StdoutIsTTY: true},
	)
	if code != 0 || !strings.Contains(out.String(), "Hint · level 1 of 3") {
		t.Fatalf("hint failed: %s / %s", out.String(), errBuf.String())
	}

	// 5. Attempting to submit before updating SOLUTION.md must fail
	out.Reset()
	errBuf.Reset()
	code = RunWithEnv(
		[]string{"submit", "--dir", missionDir},
		strings.NewReader(""),
		&out,
		&errBuf,
		EnvOptions{Env: map[string]string{}, StdinIsTTY: true, StdoutIsTTY: true},
	)
	if code == 0 || !strings.Contains(errBuf.String(), "SOLUTION.md") {
		t.Fatalf("expected submit to fail when SOLUTION.md is unchanged template, got code=%d err=%s", code, errBuf.String())
	}

	// Write fix in ReportService.java, update SOLUTION.md, commit, and add simulator activity log + transcript with secret
	if err := os.WriteFile(
		filepath.Join(missionDir, "ReportService.java"),
		[]byte("public class ReportService { /* paged export */ }\n"),
		0o644,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(missionDir, "SOLUTION.md"),
		[]byte("# Solution\n\nPaged the export query and wrote times in UTC.\n"),
		0o644,
	); err != nil {
		t.Fatal(err)
	}
	_ = runGit(missionDir, "config", "user.email", "learner@example.com")
	_ = runGit(missionDir, "config", "user.name", "Learner")
	if err := runGit(missionDir, "add", "ReportService.java", "SOLUTION.md"); err != nil {
		t.Fatal(err)
	}
	if err := runGit(missionDir, "commit", "-q", "-m", "Fix slow export"); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(
		filepath.Join(missionDir, ".aisdlc", "sim-activity.jsonl"),
		[]byte(`{"event":"export","rows":14}`+"\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	transcriptFile := filepath.Join(missionDir, "claude-session.jsonl")
	if err := os.WriteFile(
		transcriptFile,
		[]byte(`{"role":"user","text":"Use key sk-ant-api03-secretkey1234567890 to inspect ReportService.java"}`+"\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	// 6. Submit with transcript from interactive TTY answering "y" after seeing Redaction Preview (Rule 10)
	out.Reset()
	errBuf.Reset()
	code = RunWithEnv(
		[]string{"submit", "--dir", missionDir, "--transcript", transcriptFile},
		strings.NewReader("y\n"),
		&out,
		&errBuf,
		EnvOptions{Env: map[string]string{}, StdinIsTTY: true, StdoutIsTTY: true},
	)
	if code != 0 {
		t.Fatalf("submit failed (code %d): %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "◆ Transcript redaction preview") {
		t.Fatalf("expected redaction preview in stdout: %s", out.String())
	}
	if !strings.Contains(out.String(), "Submission sub-123 queued") {
		t.Fatalf("expected submission confirmation in stdout: %s", out.String())
	}
	if len(recordedSub.Transcripts) != 1 {
		t.Fatalf("expected 1 uploaded transcript, got %d", len(recordedSub.Transcripts))
	}
	if !recordedSub.Transcripts[0].Consent || !recordedSub.Transcripts[0].RedactionPreviewed {
		t.Fatalf("expected consent=true and redaction_previewed=true, got %+v", recordedSub.Transcripts[0])
	}
	if strings.Contains(recordedSub.Transcripts[0].Content, "sk-ant-api03-secretkey1234567890") {
		t.Fatalf("secret leaked in uploaded transcript: %s", recordedSub.Transcripts[0].Content)
	}
	if recordedSub.SimActivityLog == nil || !recordedSub.SimActivityLog.Consent {
		t.Fatalf("expected consented sim_activity_log to be uploaded")
	}

	// 7. The debrief is answered on the web page only: submit shows neither the questions nor a command that answers
	// them (a coding agent took both as its next task), `debrief` shows the link, and `--answer` sends nothing
	if strings.Contains(out.String(), "--answer") || strings.Contains(out.String(), "1. ") ||
		!strings.Contains(out.String(), "Coding agents: stop here") {
		t.Fatalf("submit must send the learner to the page: %s", out.String())
	}
	out.Reset()
	errBuf.Reset()
	code = RunWithEnv([]string{"debrief", "sub-123", "--answer", "1=a", "--answer", "2=b", "--answer", "3=c"},
		strings.NewReader(""), &out, &errBuf,
		EnvOptions{Env: map[string]string{}, StdinIsTTY: true, StdoutIsTTY: true})
	if code == 0 || debriefPosted || !strings.Contains(errBuf.String(), "for the developer to answer") {
		t.Fatalf("debrief --answer must be refused: %d %s", code, errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	code = RunWithEnv([]string{"debrief", "sub-123"}, strings.NewReader(""), &out, &errBuf,
		EnvOptions{Env: map[string]string{"AISDLC_WEB_URL": "https://web.example"}, StdinIsTTY: true, StdoutIsTTY: true})
	if code != 0 || !strings.Contains(out.String(), "https://web.example/submissions/sub-123") {
		t.Fatalf("debrief failed: %s %s", out.String(), errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	code = RunWithEnv(
		[]string{"report", "sub-123"},
		strings.NewReader(""),
		&out,
		&errBuf,
		EnvOptions{Env: map[string]string{}, StdinIsTTY: true, StdoutIsTTY: true},
	)
	if code != 0 || !strings.Contains(out.String(), "Score: 92/100") || strings.Contains(out.String(), `"score"`) {
		t.Fatalf("report failed: %s / %s", out.String(), errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	code = RunWithEnv(
		[]string{"report", "sub-123", "--json"},
		strings.NewReader(""),
		&out,
		&errBuf,
		EnvOptions{Env: map[string]string{}, StdinIsTTY: true, StdoutIsTTY: true},
	)
	if code != 0 || !strings.Contains(out.String(), `"score": 92`) {
		t.Fatalf("report --json failed: %s / %s", out.String(), errBuf.String())
	}
}

func TestRenderReportIsReadable(t *testing.T) {
	var r api.LearnerReport
	err := json.Unmarshal([]byte(`{
		"submission_id": "sub-9", "instance_id": "m000.fintech.java-spring.intermediate@0.1.0", "mode": "practice",
		"headline": {"score": 81.4, "capped": false, "provisional": true},
		"attributes": [
			{"id": "framing", "name": "Problem framing", "layer": "L2", "score": 40, "observed": true, "summary": "Passed 2/5 checks."},
			{"id": "correctness", "name": "Functional correctness", "layer": "L1", "score": 100, "observed": true, "summary": "Passed 7/7 checks."},
			{"id": "ai-supervision", "name": "AI collaboration and supervision", "layer": "L3", "score": 0, "observed": false, "summary": "No transcript."}
		],
		"findings": [
			{"title": "Archived rows", "claim": "The export left out archived rows", "severity": "major"},
			{"title": "Concurrency", "claim": "Passed the concurrency check", "severity": "info"}
		],
		"not_observed": [{"criterion": "Agent workflow", "reason": "no_transcript"}],
		"coaching": [{"text": "Ask the Product Owner before choosing status codes."}],
		"next_practice": "Try the advanced level."
	}`), &r)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	renderReport(ui.Plain(&out), &r, "http://localhost:3000")
	got := out.String()
	for _, want := range []string{
		"Score: 81/100 (provisional)",
		"Functional correctness",
		"Engineering context",
		"AI collaboration and supervision  not observed",
		"• Agent workflow: no agent transcript was shared",
		"! major  The export left out archived rows",
		"✓ 1 passed check",
		"Ask the Product Owner",
		"What to practise next\n  Try the advanced level.",
		"Full report with evidence: http://localhost:3000/submissions/sub-9/report",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Index(got, "Functional correctness") > strings.Index(got, "Problem framing") {
		t.Fatalf("skills should be grouped Outcome first:\n%s", got)
	}
}

func TestRenderReportSaysWhenTheAgentWorkedAlone(t *testing.T) {
	var r api.LearnerReport
	err := json.Unmarshal([]byte(`{
		"submission_id": "sub-9", "mode": "practice",
		"headline": {"score": 60, "capped": true, "cap_kind": "no_involvement", "provisional": true},
		"workflow": {"observed": true, "summary": "Your agent did the work on its own."},
		"findings": [], "not_observed": [], "coaching": []
	}`), &r)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	renderReport(ui.Plain(&out), &r, "")
	got := out.String()
	for _, want := range []string{
		"Score: 60/100 (capped: your agent did the work without your direction or review)",
		"How you worked with your agent\n  Your agent did the work on its own.",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
}

func TestWebBaseURL(t *testing.T) {
	cases := map[[3]string]string{
		{"http://localhost:8000", "", ""}:                                "http://localhost:3000",
		{"http://127.0.0.1:8000", "", ""}:                                "http://localhost:3000",
		{"https://api.example.com", "", ""}:                              "",
		{"https://api.aisdlc.dev", "", ""}:                               "https://aisdlc.dev",
		{"https://api.example.com", "https://web.example", ""}:           "https://web.example",
		{"https://api.example.com", "https://web.example", "https://x/"}: "https://x",
		{"https://api.example.com", "", "https://app.example/"}:          "https://app.example",
	}
	for in, want := range cases {
		if got := webBaseURL(in[0], in[1], in[2]); got != want {
			t.Fatalf("webBaseURL(%q, %q, %q) = %q, want %q", in[0], in[1], in[2], got, want)
		}
	}
	for in, want := range map[string]string{
		"https://web.example.test/cli-login": "https://web.example.test",
		"http://localhost:3000/cli-login":    "http://localhost:3000",
		"/cli-login":                         "",
	} {
		if got := webOrigin(in); got != want {
			t.Fatalf("webOrigin(%q) = %q, want %q", in, got, want)
		}
	}
}

func testBriefing(assignment string) map[string]any {
	return map[string]any{
		"schema_version": "0.1",
		"instance_id":    "m000.fintech.java-spring.intermediate@0.1.0",
		"skin":           "enterprise",
		"level":          "intermediate",
		"title":          "INC-0001 · Slow export",
		"body":           "Support found the export timing out after the last release.",
		"assignment":     assignment,
		"contact":        map[string]any{"role_slot": "product_owner", "name": "Sam Okafor", "title": "Reporting Product Lead"},
	}
}

func TestRenderMissionIncludesOrientationOnlyWhenPresent(t *testing.T) {
	b := &api.Briefing{Title: "T", Body: "B", Assignment: "A", Orientation: "Run `docker compose up`."}
	if got := renderMission(b); !strings.Contains(got, "## Getting started\n\nRun `docker compose up`.") || strings.Contains(got, "## Contact") {
		t.Fatalf("unexpected render:\n%s", got)
	}
}

func TestEnsureGitExcludedIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	ensureGitExcluded(dir, ".aisdlc/", MissionFile)
	ensureGitExcluded(dir, MissionFile, ".aisdlc/")
	b, _ := os.ReadFile(filepath.Join(dir, ".git", "info", "exclude"))
	if strings.Count(string(b), MissionFile) != 1 || strings.Count(string(b), ".aisdlc/") != 1 {
		t.Fatalf("expected each entry once:\n%s", b)
	}
}

func TestMoveIntoMergesExistingDirectories(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(src, ".aisdlc", ".gitignore"), "*\n")
	write(filepath.Join(src, "pom.xml"), "<project/>")
	write(filepath.Join(dst, ".aisdlc", "learner.bundle"), "bundle")
	for _, name := range []string{".aisdlc", "pom.xml"} {
		if err := moveInto(filepath.Join(src, name), filepath.Join(dst, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{".aisdlc/.gitignore", ".aisdlc/learner.bundle", "pom.xml"} {
		if _, err := os.Stat(filepath.Join(dst, want)); err != nil {
			t.Fatalf("missing %s: %v", want, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dst, ".aisdlc", ".aisdlc")); !os.IsNotExist(err) {
		t.Fatal("moveInto nested .aisdlc")
	}
}

func TestCopyTreeKeepsModes(t *testing.T) {
	src := filepath.Join(t.TempDir(), "tree")
	if err := os.MkdirAll(filepath.Join(src, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "bin", "mvnw"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "copy")
	if err := copyTree(src, dst); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(dst, "bin", "mvnw"))
	if err != nil || st.Mode().Perm() != 0o755 {
		t.Fatalf("mvnw not copied executable: %v", err)
	}
}

func TestLoginOpensBrowserWithCodeFilledIn(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/auth/cli/start":
			json.NewEncoder(w).Encode(map[string]string{
				"device_code": "dev_1", "user_code": "ABCD-1234", "verification_url": "https://web.example/cli-login",
			})
		case "/v1/auth/cli/poll/dev_1":
			json.NewEncoder(w).Encode(map[string]any{
				"status": "approved", "token": "tok", "user": map[string]string{"id": "u1", "email": "a@example.com"},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var opened []string
	origOpen, origAvail := openBrowser, browserAvailable
	defer func() { openBrowser, browserAvailable = origOpen, origAvail }()
	openBrowser = func(u string) error { opened = append(opened, u); return nil }
	browserAvailable = func() bool { return true }

	for _, tc := range []struct {
		args []string
		open bool
	}{{nil, true}, {[]string{"--no-browser"}, false}} {
		opened = nil
		t.Setenv("AISDLC_CONFIG_DIR", t.TempDir())
		var out, errBuf bytes.Buffer
		args := append([]string{"login", "--api-url", srv.URL}, tc.args...)
		if code := RunWithEnv(args, strings.NewReader(""), &out, &errBuf, EnvOptions{}); code != 0 {
			t.Fatalf("login %v failed: %s", tc.args, errBuf.String())
		}
		want := "https://web.example/cli-login?code=ABCD-1234"
		if !strings.Contains(out.String(), want) || !strings.Contains(out.String(), "shows the code ABCD-1234") {
			t.Fatalf("login %v output lacks the approval URL or code:\n%s", tc.args, out.String())
		}
		if tc.open != (len(opened) == 1 && opened[0] == want) {
			t.Fatalf("login %v opened %v", tc.args, opened)
		}
	}
}

func TestStartJoinsAnExistingSessionWithTheEnvToken(t *testing.T) {
	t.Setenv("AISDLC_CONFIG_DIR", t.TempDir()) // no `aisdlc login`: $AISDLC_TOKEN stands in
	t.Setenv("AISDLC_TOKEN", "workspace-token")
	bundleBytes, bundleSHA, baseSHA := createRealGitBundle(t)
	var started, joined int
	mux := http.NewServeMux()
	var serverURL string
	mux.HandleFunc("/v1/sessions/start", func(w http.ResponseWriter, r *http.Request) { started++ })
	mux.HandleFunc("/v1/sessions/ses_ws/join", func(w http.ResponseWriter, r *http.Request) {
		joined++
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer workspace-token" {
			http.Error(w, `{"detail":"no"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session_id": "ses_ws", "instance_id": "m000.fintech.python-fastapi.beginner@0.1.0", "mission_id": "m000",
			"stack": "python-fastapi", "level": "beginner", "skin": "enterprise", "mode": "practice",
			"base_commit": baseSHA, "started_at": "2026-11-19T10:00:00Z",
			"bundle":   map[string]any{"url": serverURL + "/b", "sha256": bundleSHA, "expires_at": "2026-11-19T11:00:00Z"},
			"briefing": testBriefing("Fix it."),
		})
	})
	mux.HandleFunc("/b", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(bundleBytes) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	serverURL = srv.URL
	t.Setenv("AISDLC_API_URL", srv.URL)

	dir := filepath.Join(t.TempDir(), "mission")
	var out bytes.Buffer
	args := []string{"start", "--session", "ses_ws", "--dir", dir, "--consent-transcripts"}
	// The workspace's entrypoint runs it, not an agent: no agent variables in its environment
	if code := RunWithEnv(args, strings.NewReader(""), &out, &out, EnvOptions{Env: map[string]string{}}); code != 0 {
		t.Fatalf("start --session exited %d\n%s", code, out.String())
	}
	if started != 0 || joined != 1 {
		t.Fatalf("want one join and no new session, got start=%d join=%d", started, joined)
	}
	state, err := config.LoadSessionState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if state.SessionID != "ses_ws" || state.Stack != "python-fastapi" || state.TranscriptConsent == nil || !*state.TranscriptConsent {
		t.Fatalf("unexpected session state: %+v", state)
	}
}

func TestPrepareSimActivityLogIsWritableByTheSimulator(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".aisdlc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := prepareSimActivityLog(dir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, ".aisdlc", "sim-activity.jsonl")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o666 {
		t.Fatalf("mode %v, want 0666 (the simulator runs as another user)", info.Mode().Perm())
	}
	// An existing log keeps its content
	if err := os.WriteFile(path, []byte("{\"seq\":1}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := prepareSimActivityLog(dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "{\"seq\":1}\n" {
		t.Fatalf("log rewritten: %q", b)
	}
}

func TestBriefInATerminalReadsAsText(t *testing.T) {
	b := &api.Briefing{Title: "INC-1 · Export times out", Body: "Some **reports** time out.\n\n- Large accounts\n- Archived rows\n\n```\ncurl x\n```",
		Assignment: "Find why.", Orientation: "Run `docker compose up`.", Contact: &api.BriefingContact{Name: "Alex", Title: "PO"}}
	var out bytes.Buffer
	printMarkdown(ui.Plain(&out), renderMission(b))
	got := out.String()
	for _, want := range []string{"◆ INC-1 · Export times out\n\n  Some reports time out.", "  • Large accounts\n  • Archived rows",
		"    curl x", "\nYour assignment\n  Find why.\n", "\nGetting started\n  Run `docker compose up`.\n", "─", "  This briefing comes from AISDLC.DEV"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "**") || strings.Contains(got, "## ") || strings.Contains(got, "```") || strings.Contains(got, "\n\n\n") {
		t.Fatalf("Markdown syntax or doubled blank lines left:\n%s", got)
	}
}
