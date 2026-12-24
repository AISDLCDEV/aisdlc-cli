// Package cli implements the `aisdlc` command-line interface (login, start, brief, ask, hint, submit, debrief, report).
package cli

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aisdlcdev/aisdlc-cli/internal/agentdetect"
	"github.com/aisdlcdev/aisdlc-cli/internal/api"
	"github.com/aisdlcdev/aisdlc-cli/internal/config"
	"github.com/aisdlcdev/aisdlc-cli/internal/redact"
	"github.com/aisdlcdev/aisdlc-cli/internal/ui"
)

const SolutionTemplateMarker = "<!-- Write your root-cause analysis and fix summary below before running `aisdlc submit` -->"

// EnvOptions allows tests to inject environment variables and TTY state.
type EnvOptions struct {
	Env         map[string]string
	StdinIsTTY  bool
	StdoutIsTTY bool
	// Color and Width style stdout for a terminal (ui.Pretty); ErrColor styles stderr. Off in tests: plain, unwrapped.
	Color    bool
	Width    int
	ErrColor bool
}

// printer formats a command's output for the terminal or, when it is not one, as plain text.
func printer(w io.Writer, envOpts EnvOptions) *ui.Printer {
	return ui.New(w, envOpts.Color, envOpts.Width)
}

type stringSliceFlag []string

func (s *stringSliceFlag) String() string { return strings.Join(*s, ",") }
func (s *stringSliceFlag) Set(val string) error {
	*s = append(*s, val)
	return nil
}

// reorderArgs moves flags before positional arguments so Go's standard `flag.FlagSet` parses flags anywhere on the line.
func reorderArgs(args []string, boolFlags map[string]bool) []string {
	var flags []string
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			flags = append(flags, a)
			name := strings.TrimLeft(a, "-")
			if strings.Contains(name, "=") {
				continue
			}
			if !boolFlags[name] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		} else {
			pos = append(pos, a)
		}
	}
	return append(flags, pos...)
}

// Run executes the CLI command and returns an exit code.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	envMap := make(map[string]string)
	for _, pair := range os.Environ() {
		if k, v, ok := strings.Cut(pair, "="); ok {
			envMap[k] = v
		}
	}
	stdinTTY := false
	stdoutTTY := false
	if f, ok := stdin.(*os.File); ok {
		if st, err := f.Stat(); err == nil && (st.Mode()&os.ModeCharDevice) != 0 {
			stdinTTY = true
		}
	}
	if f, ok := stdout.(*os.File); ok {
		if st, err := f.Stat(); err == nil && (st.Mode()&os.ModeCharDevice) != 0 {
			stdoutTTY = true
		}
	}
	width := 0
	if f, ok := stdout.(*os.File); ok && stdoutTTY {
		width = ui.TermWidth(f)
	}
	color, wrap := ui.Pretty(stdoutTTY, envMap, width)
	errColor := false
	if f, ok := stderr.(*os.File); ok {
		if st, err := f.Stat(); err == nil && (st.Mode()&os.ModeCharDevice) != 0 {
			errColor, _ = ui.Pretty(true, envMap, 0)
		}
	}
	return RunWithEnv(args, stdin, stdout, stderr, EnvOptions{
		Env:         envMap,
		StdinIsTTY:  stdinTTY,
		StdoutIsTTY: stdoutTTY,
		Color:       color,
		Width:       wrap,
		ErrColor:    errColor,
	})
}

// RunWithEnv executes the CLI with explicit environment/TTY options for deterministic testing.
func RunWithEnv(args []string, stdin io.Reader, stdout, stderr io.Writer, envOpts EnvOptions) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}

	subcmd := args[0]
	rest := args[1:]

	var err error
	switch subcmd {
	case "version", "--version", "-v":
		fmt.Fprintf(stdout, "aisdlc %s\n", config.Version)
		return 0
	case "help", "--help", "-h":
		printUsage(stdout)
		return 0
	case "login":
		err = cmdLogin(rest, stdout, envOpts)
	case "start":
		err = cmdStart(rest, stdin, stdout, envOpts)
	case "consent":
		err = cmdConsent(rest, stdin, stdout, envOpts)
	case "ask":
		err = cmdAsk(rest, stdout, envOpts)
	case "hint":
		err = cmdHint(rest, stdout, envOpts)
	case "brief":
		err = cmdBrief(rest, stdout, envOpts)
	case "images":
		err = cmdImages(rest, stdout, envOpts)
	case "submit":
		err = cmdSubmit(rest, stdin, stdout, envOpts)
	case "debrief":
		err = cmdDebrief(rest, stdout, envOpts)
	case "report":
		err = cmdReport(rest, stdout, envOpts)
	default:
		fmt.Fprintf(stderr, "unknown subcommand %q\n\n", subcmd)
		printUsage(stderr)
		return 2
	}

	if err != nil {
		fmt.Fprintln(stderr)
		ui.New(stderr, envOpts.ErrColor, envOpts.Width).Failure("error: " + err.Error())
		return 1
	}
	return 0
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, `AISDLC.DEV CLI — flight simulator for AI-native software engineering

Usage:
  aisdlc login [--api-url URL] [--no-browser] [--dev-email EMAIL] [--token TOKEN]
  aisdlc start <mission> --stack <stack> [--level intermediate] [--skin enterprise] [--mode practice] [--dir DIR] [--devcontainer]
               [--consent-transcripts | --no-transcripts]
  aisdlc start --session ID [--dir DIR] [--consent-transcripts]   (browser-mode workspace: join its session)
  aisdlc consent [--yes | --no] [--dir DIR]
  aisdlc brief [--dir DIR]
  aisdlc images [--dir DIR]
  aisdlc ask "<question>" [--role ROLE] [--dir DIR]
  aisdlc hint [--level 1|2|3] [--dir DIR]
  aisdlc submit [--dir DIR] [--transcript PATH...] [--consent-transcripts] [--no-sim-log]
  aisdlc debrief <submission_id> --answer "1=..." --answer "2=..." --answer "3=..."
  aisdlc report <submission_id> [--json]`)
}

func cmdLogin(args []string, stdout io.Writer, envOpts EnvOptions) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	apiURL := fs.String("api-url", "", "AISDLC.DEV API base URL")
	devEmail := fs.String("dev-email", "", "Zero-cloud dev login email")
	devName := fs.String("dev-name", "Local Developer", "Zero-cloud dev login display name")
	token := fs.String("token", "", "Pre-issued Bearer token")
	noBrowser := fs.Bool("no-browser", false, "Print the approval URL instead of opening the browser")
	if err := fs.Parse(reorderArgs(args, map[string]bool{"no-browser": true})); err != nil {
		return err
	}

	cfg, err := config.LoadUserConfig()
	if err != nil {
		return err
	}
	if *apiURL != "" {
		cfg.APIURL = strings.TrimRight(*apiURL, "/")
	}
	client := api.NewClient(cfg.APIURL, *token)

	if *token != "" {
		cfg.Token = *token
		if err := config.SaveUserConfig(cfg); err != nil {
			return err
		}
		printer(stdout, envOpts).Success("Authenticated with a token against " + cfg.APIURL)
		return nil
	}

	if *devEmail != "" {
		resp, err := client.DevLogin(*devEmail, *devName)
		if err != nil {
			return err
		}
		cfg.Token = resp.Token
		cfg.UserID = resp.User.ID
		cfg.Email = resp.User.Email
		cfg.Name = resp.User.Name
		if err := config.SaveUserConfig(cfg); err != nil {
			return err
		}
		printer(stdout, envOpts).Success(fmt.Sprintf("Logged in as %s (%s) on %s", cfg.Email, cfg.UserID, cfg.APIURL))
		return nil
	}

	startResp, err := client.StartCLILogin()
	if err != nil {
		return err
	}
	link := approvalURL(startResp.VerificationURL, startResp.UserCode)
	p := printer(stdout, envOpts)
	p.Title("Log in to AISDLC.DEV", cfg.APIURL)
	if !*noBrowser && browserAvailable() && openBrowser(link) == nil {
		p.Para("Your browser is open to approve this login. If it did not open, go to:")
	} else {
		p.Para("Open this link in your browser to approve this login:")
	}
	p.Blank()
	p.Para(p.Accent(link))
	p.Blank()
	p.Para("Approve only if the page shows the code " + p.Bold(startResp.UserCode) + ". Sign in first if the page asks.")
	p.Blank()
	p.Note("Waiting for approval…")

	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		pollResp, err := client.PollCLILogin(startResp.DeviceCode)
		if err != nil {
			return err
		}
		if pollResp.Status == "approved" && pollResp.Token != "" {
			cfg.Token = pollResp.Token
			cfg.WebURL = webOrigin(startResp.VerificationURL)
			if pollResp.User != nil {
				cfg.UserID = pollResp.User.ID
				cfg.Email = pollResp.User.Email
				cfg.Name = pollResp.User.Name
			}
			if err := config.SaveUserConfig(cfg); err != nil {
				return err
			}
			p.Blank()
			p.Success("Logged in as " + p.Bold(cfg.Email))
			p.Section("Your agent's transcript")
			p.Para(transcriptLoginNote)
			p.Section("Next")
			p.Para("Start a mission with the command on its page on the web.")
			p.Blank()
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("CLI login timed out waiting for approval")
}

// autoTranscriptAgents are the agents whose sessions `aisdlc submit` finds by itself.
const autoTranscriptAgents = "Claude Code, Codex, GitHub Copilot (VS Code agent mode or the Copilot CLI), Cursor, OpenCode, Gemini CLI, OpenHands, Antigravity and pi"

// printManualTranscriptHelp tells a learner using another agent how to add its chat by hand.
func printManualTranscriptHelp(p *ui.Printer) {
	p.Para("With another agent, add its chat yourself:")
	p.Bullets(
		"save it in the mission folder under .aisdlc/transcripts/ as Markdown, with \"## User\" before each of your "+
			"messages and \"## Assistant\" before each reply",
		"or as JSONL, one {\"role\": \"user\" or \"assistant\", \"content\": \"...\"} per line",
		"or name the file with `aisdlc submit --transcript <path>`",
	)
	p.Para("Submit shows it redacted and asks before uploading.")
}

// printTranscriptConsent explains, before asking, what uploading a transcript means.
func printTranscriptConsent(p *ui.Printer) {
	p.Section("Your agent's transcript")
	p.Para("Your coding agent's session transcript shows how you worked with it: what you asked, what you checked and " +
		"what you accepted. With it, your report scores how you supervised the agent (directing it, checking its work) " +
		"and coaches you on it. Without it, that part is marked \"not observed\" and is not scored in Practice. " +
		"Benchmark submissions need it.")
	p.Blank()
	p.Para("If you agree, `aisdlc submit`:")
	p.Bullets(
		"finds the sessions you ran in this mission folder with "+autoTranscriptAgents,
		"redacts secrets, tokens, keys and personal details (email addresses, your user name and home folder) before "+
			"anything is uploaded",
		"prints the redaction preview and saves it to .aisdlc/transcript-preview.txt",
	)
	p.Para("You can change your answer any time with `aisdlc consent`.")
	p.Blank()
	printManualTranscriptHelp(p)
	p.Blank()
}

// transcriptLoginNote tells the learner at login that `aisdlc start` will ask about transcripts, and why.
const transcriptLoginNote = "When you start a mission, you'll be asked whether to upload your coding agent's transcript " +
	"(secrets and personal details redacted). It lets your report show how you worked with the agent. Sessions of " +
	autoTranscriptAgents + " are found by themselves; with another agent you can add the chat by hand " +
	"(`aisdlc submit --help`)."

// askedByAgent reports whether a known coding-agent environment variable is set: consent must come from the
// learner, so an agent may record "no" but never "yes".
func askedByAgent(envOpts EnvOptions) bool {
	return agentdetect.Detect(envOpts.Env, true, true).AskedBy == "agent"
}

// promptTranscriptConsent prints the explanation and reads y/N from the terminal (default no).
func promptTranscriptConsent(stdin io.Reader, p *ui.Printer) bool {
	printTranscriptConsent(p)
	p.Ask("Upload your coding agent's redacted transcript with your submission?")
	line, _ := bufio.NewReader(stdin).ReadString('\n')
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "y" || ans == "yes"
}

func setTranscriptConsent(state *config.SessionState, consent bool) {
	state.TranscriptConsent = &consent
	state.TranscriptConsentAt = time.Now().UTC().Format(time.RFC3339)
}

func cmdStart(args []string, stdin io.Reader, stdout io.Writer, envOpts EnvOptions) error {
	fs := flag.NewFlagSet("start", flag.ContinueOnError)
	stack := fs.String("stack", "", "Target stack (e.g. java-spring)")
	level := fs.String("level", "intermediate", "Mission level (beginner|intermediate|advanced)")
	skin := fs.String("skin", "enterprise", "Narrative skin (enterprise|story)")
	mode := fs.String("mode", "practice", "Session mode (practice|benchmark)")
	dir := fs.String("dir", "", "Target directory to initialize (defaults to ./<mission>-<stack>)")
	devcontainer := fs.Bool("devcontainer", false, "Generate optional .devcontainer/ configuration")
	consentFlag := fs.Bool("consent-transcripts", false, "Consent now to uploading redacted agent transcripts at submit")
	noTranscripts := fs.Bool("no-transcripts", false, "Do not upload agent transcripts at submit")
	joinID := fs.String("session", "", "Join a session started elsewhere (a browser-mode workspace) instead of starting one")
	if err := fs.Parse(reorderArgs(args, map[string]bool{
		"devcontainer": true, "consent-transcripts": true, "no-transcripts": true,
	})); err != nil {
		return err
	}
	if *consentFlag && *noTranscripts {
		return fmt.Errorf("use either --consent-transcripts or --no-transcripts, not both")
	}
	if *consentFlag && askedByAgent(envOpts) {
		return fmt.Errorf("transcript consent must come from you, not your coding agent: run `aisdlc consent` in your own terminal")
	}

	cfg, err := config.LoadUserConfig()
	if err != nil {
		return err
	}
	if cfg.Token == "" {
		return fmt.Errorf("not logged in; run `aisdlc login` first")
	}
	client := api.NewClient(cfg.APIURL, cfg.Token)

	// A browser-mode workspace joins the session the API created for it; nothing new is created, so the folder
	// checks below can follow the call
	var joined *api.StartSessionResponse
	pos := fs.Args()
	var missionID string
	if *joinID != "" {
		joined, err = client.JoinSession(*joinID)
		if err != nil {
			return err
		}
		missionID, *stack = joined.MissionID, joined.Stack
	} else {
		if len(pos) < 1 {
			return fmt.Errorf("missing <mission> argument (e.g. `aisdlc start m001 --stack java-spring`)")
		}
		missionID = pos[0]
		if *stack == "" {
			return fmt.Errorf("--stack is required (e.g. `--stack java-spring`)")
		}
	}

	targetDir := *dir
	if targetDir == "" {
		targetDir = fmt.Sprintf("%s-%s", missionID, *stack)
	}
	absDir, err := filepath.Abs(targetDir)
	if err != nil {
		return err
	}

	// Check the folder and ask about transcripts before the server creates a session: a failed or repeated start must
	// not leave a session behind, and must never overwrite work in a folder that already holds a mission
	if prev, err := config.LoadSessionState(absDir); err == nil && prev.SessionID != "" {
		return fmt.Errorf("%s already holds %s, started %s: keep working there (`aisdlc brief` shows the briefing). "+
			"To start again from scratch, delete that folder or choose another with --dir", absDir, prev.InstanceID, prev.StartedAt)
	}
	createdDir := false
	if entries, err := os.ReadDir(absDir); err == nil && len(entries) > 0 {
		return fmt.Errorf("%s is not empty: choose a new or empty folder with --dir", absDir)
	} else if os.IsNotExist(err) {
		createdDir = true
	}
	// Ask once, while the learner is at the terminal, so a later `submit` run by the agent can still upload
	var consent *bool
	switch {
	case *consentFlag:
		consent = boolPtr(true)
	case *noTranscripts:
		consent = boolPtr(false)
	case envOpts.StdinIsTTY && envOpts.StdoutIsTTY && !askedByAgent(envOpts):
		consent = boolPtr(promptTranscriptConsent(stdin, printer(stdout, envOpts)))
	}

	resp := joined
	if resp == nil {
		resp, err = client.StartSession(api.StartSessionRequest{
			MissionID: missionID,
			Stack:     *stack,
			Level:     *level,
			Skin:      *skin,
			Mode:      *mode,
		})
		if err != nil {
			return err
		}
	}

	// A start that fails from here on removes the folder it created, so running it again works
	ok := false
	defer func() {
		if !ok && createdDir {
			_ = os.RemoveAll(absDir)
		}
	}()

	bundleBytes, verifiedSHA, err := client.DownloadBundle(resp.Bundle.URL, resp.Bundle.SHA256)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return fmt.Errorf("create mission directory: %w", err)
	}
	metaDir := filepath.Join(absDir, ".aisdlc")
	if err := os.MkdirAll(metaDir, 0o755); err != nil {
		return err
	}
	bundleFile := filepath.Join(metaDir, "learner.bundle")
	if err := os.WriteFile(bundleFile, bundleBytes, 0o600); err != nil {
		return fmt.Errorf("write bundle file: %w", err)
	}

	baseCommit, err := initRepoFromBundleOrFallback(absDir, bundleFile, resp.BaseCommit)
	if err != nil {
		return err
	}
	if err := prepareSimActivityLog(absDir); err != nil {
		return err
	}

	if *devcontainer {
		if err := writeDevcontainerConfig(absDir, missionID, *stack); err != nil {
			return err
		}
	}

	state := &config.SessionState{
		SessionID:    resp.SessionID,
		InstanceID:   resp.InstanceID,
		MissionID:    resp.MissionID,
		Stack:        resp.Stack,
		Level:        resp.Level,
		Skin:         resp.Skin,
		Mode:         resp.Mode,
		BaseCommit:   baseCommit,
		StartedAt:    resp.StartedAt,
		BundleSHA256: verifiedSHA,
	}
	if consent != nil {
		setTranscriptConsent(state, *consent)
	}
	images := "" // shown with the session fields
	if resp.ImagePull != nil {
		if _, images, err = setupImages(absDir, resp.ImagePull, state); err != nil {
			return err
		}
	}
	if err := config.SaveSessionState(absDir, state); err != nil {
		return err
	}

	p := printer(stdout, envOpts)
	p.Blank()
	p.Success("Mission started: " + p.Bold(resp.InstanceID))
	p.Blank()
	fields := []ui.Field{
		{Label: "Session", Value: resp.SessionID},
		{Label: "Folder", Value: absDir},
		{Label: "Base commit", Value: baseCommit},
		{Label: "Bundle SHA", Value: verifiedSHA + " (verified)"},
	}
	if images != "" {
		fields = append(fields, ui.Field{Label: "Simulator images", Value: images})
	}
	switch {
	case state.TranscriptConsent == nil:
		fields = append(fields, ui.Field{Label: "Transcripts", Value: "not decided; run `aisdlc consent` in your terminal before you submit"})
	case *state.TranscriptConsent:
		fields = append(fields, ui.Field{Label: "Transcripts", Value: "will be uploaded, redacted, with your submission (change: `aisdlc consent --no`)"})
	default:
		fields = append(fields, ui.Field{Label: "Transcripts", Value: "will not be uploaded (change: `aisdlc consent --yes`)"})
	}
	p.Fields(fields...)
	if resp.Briefing != nil {
		if err := writeMission(absDir, resp.Briefing); err != nil {
			return fmt.Errorf("write %s: %w", MissionFile, err)
		}
		p.Section(resp.Briefing.Title)
		p.Para(resp.Briefing.Assignment)
	}
	p.Section("Next")
	p.Command("cd " + absDir)
	if resp.Briefing != nil {
		p.Para("Read the full briefing in " + MissionFile + " (or run `aisdlc brief`), then work the mission with your agent.")
	}
	p.Blank()
	ok = true
	return nil
}

func boolPtr(b bool) *bool { return &b }

// moveInto moves src to dst, merging into a directory that already exists there (the repository's .aisdlc/ into the
// one holding the bundle) and copying when a rename cannot cross file systems. No external `cp`, so Windows works.
func moveInto(src, dst string) error {
	st, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if st.IsDir() {
		if dstSt, err := os.Stat(dst); err == nil && dstSt.IsDir() {
			entries, err := os.ReadDir(src)
			if err != nil {
				return err
			}
			for _, e := range entries {
				if err := moveInto(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
					return err
				}
			}
			return nil
		}
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	return copyTree(src, dst)
}

// copyTree copies a file, symlink or directory tree, keeping permission bits.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		switch {
		case info.IsDir():
			return os.MkdirAll(target, info.Mode().Perm())
		case info.Mode()&os.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			_ = os.Remove(target)
			return os.Symlink(link, target)
		default:
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			return os.WriteFile(target, data, info.Mode().Perm())
		}
	})
}

func initRepoFromBundleOrFallback(absDir, bundleFile, fallbackBaseCommit string) (string, error) {
	// Try cloning the git bundle into a temporary directory and moving `.git` + working tree into absDir
	tmpClone, err := os.MkdirTemp("", "aisdlc-bundle-clone-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpClone)

	cloneTarget := filepath.Join(tmpClone, "repo")
	cloneCmd := exec.Command("git", "clone", bundleFile, cloneTarget)
	if cloneCmd.Run() == nil {
		// Copy cloned tree into absDir
		entries, err := os.ReadDir(cloneTarget)
		if err != nil {
			return "", err
		}
		for _, e := range entries {
			if err := moveInto(filepath.Join(cloneTarget, e.Name()), filepath.Join(absDir, e.Name())); err != nil {
				return "", fmt.Errorf("copy %s: %w", e.Name(), err)
			}
		}
	} else {
		// Synthetic bundle in unit tests: initialize a real git repository so `git rev-parse` and `git diff` work cleanly
		if err := runGit(absDir, "init", "-q"); err != nil {
			return "", err
		}
		_ = runGit(absDir, "config", "user.email", "learner@aisdlc.dev")
		_ = runGit(absDir, "config", "user.name", "Learner")
		readmePath := filepath.Join(absDir, "README.md")
		if _, err := os.Stat(readmePath); os.IsNotExist(err) {
			_ = os.WriteFile(readmePath, []byte("# Mission Workspace\n"), 0o644)
		}
		solPath := filepath.Join(absDir, "SOLUTION.md")
		if _, err := os.Stat(solPath); os.IsNotExist(err) {
			_ = os.WriteFile(solPath, []byte("# Solution\n\n"+SolutionTemplateMarker+"\n"), 0o644)
		}
		if err := runGit(absDir, "add", "README.md", "SOLUTION.md"); err != nil {
			return "", err
		}
		if err := runGit(absDir, "commit", "-q", "-m", "Initial mission base"); err != nil {
			return "", err
		}
	}

	// Ensure .aisdlc/, .devcontainer/ and MISSION.md are excluded from git status/diffs
	ensureGitExcluded(absDir, ".aisdlc/", ".devcontainer/", MissionFile)

	// Ensure SOLUTION.md exists
	solPath := filepath.Join(absDir, "SOLUTION.md")
	if _, err := os.Stat(solPath); os.IsNotExist(err) {
		_ = os.WriteFile(solPath, []byte("# Solution\n\n"+SolutionTemplateMarker+"\n"), 0o644)
	}

	headSHA, err := gitOutput(absDir, "rev-parse", "HEAD")
	if err != nil || len(headSHA) != 40 {
		return fallbackBaseCommit, nil
	}
	return headSHA, nil
}

// ensureGitExcluded appends each missing entry to .git/info/exclude so it never shows up in status or diffs.
func ensureGitExcluded(absDir string, entries ...string) {
	excludeFile := filepath.Join(absDir, ".git", "info", "exclude")
	_ = os.MkdirAll(filepath.Dir(excludeFile), 0o755)
	existing, _ := os.ReadFile(excludeFile)
	lines := strings.Split(string(existing), "\n")
	var add []string
	for _, e := range entries {
		found := false
		for _, l := range lines {
			if strings.TrimSpace(l) == e {
				found = true
				break
			}
		}
		if !found {
			add = append(add, e)
		}
	}
	if len(add) > 0 {
		_ = os.WriteFile(excludeFile, append(existing, []byte("\n"+strings.Join(add, "\n")+"\n")...), 0o644)
	}
}

// MissionFile holds the session's mission briefing in the workspace root. It is git-excluded: not part of the repo.
const MissionFile = "MISSION.md"

// renderMission formats the briefing as Markdown for MISSION.md.
func renderMission(b *api.Briefing) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "# %s\n\n%s\n\n## Your assignment\n\n%s\n", b.Title, b.Body, b.Assignment)
	if b.Orientation != "" {
		fmt.Fprintf(&sb, "\n## Getting started\n\n%s\n", b.Orientation)
	}
	if b.Contact != nil {
		fmt.Fprintf(&sb, "\n## Contact\n\n%s, %s\n", b.Contact.Name, b.Contact.Title)
	}
	sb.WriteString("\n---\n\n_This briefing comes from AISDLC.DEV and is not part of the repository. " +
		"Run `aisdlc brief` to show it again._\n")
	return sb.String()
}

func writeMission(absDir string, b *api.Briefing) error {
	ensureGitExcluded(absDir, MissionFile)
	return os.WriteFile(filepath.Join(absDir, MissionFile), []byte(renderMission(b)), 0o644)
}

// cmdBrief re-fetches the session's briefing, rewrites MISSION.md and prints it.
func cmdBrief(args []string, stdout io.Writer, envOpts EnvOptions) error {
	fs := flag.NewFlagSet("brief", flag.ContinueOnError)
	dir := fs.String("dir", ".", "Mission directory")
	if err := fs.Parse(reorderArgs(args, map[string]bool{})); err != nil {
		return err
	}
	absDir, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	state, err := config.LoadSessionState(absDir)
	if err != nil {
		return err
	}
	cfg, err := config.LoadUserConfig()
	if err != nil {
		return err
	}
	resp, err := api.NewClient(cfg.APIURL, cfg.Token).GetSession(state.SessionID)
	if err != nil {
		return err
	}
	if resp.Briefing == nil {
		return fmt.Errorf("no briefing is available for this session")
	}
	if err := writeMission(absDir, resp.Briefing); err != nil {
		return fmt.Errorf("write %s: %w", MissionFile, err)
	}
	md := renderMission(resp.Briefing)
	if !envOpts.Color { // piped or read by an agent: the Markdown as it is in MISSION.md
		fmt.Fprint(stdout, md)
		return nil
	}
	printMarkdown(printer(stdout, envOpts), md)
	return nil
}

func writeDevcontainerConfig(absDir, missionID, stack string) error {
	dcDir := filepath.Join(absDir, ".devcontainer")
	if err := os.MkdirAll(dcDir, 0o755); err != nil {
		return err
	}
	doc := map[string]any{
		"name":              fmt.Sprintf("AISDLC.DEV %s (%s)", missionID, stack),
		"dockerComposeFile": "../docker-compose.yml",
		"service":           "app",
		"workspaceFolder":   "/workspace",
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dcDir, "devcontainer.json"), append(b, '\n'), 0o644)
}

func cmdAsk(args []string, stdout io.Writer, envOpts EnvOptions) error {
	fs := flag.NewFlagSet("ask", flag.ContinueOnError)
	role := fs.String("role", "", "Optional stakeholder role slot (e.g. product_owner)")
	dir := fs.String("dir", ".", "Mission directory")
	if err := fs.Parse(reorderArgs(args, map[string]bool{})); err != nil {
		return err
	}

	pos := fs.Args()
	if len(pos) == 0 {
		return fmt.Errorf("missing question text (usage: `aisdlc ask \"<question>\"`)")
	}
	question := strings.TrimSpace(strings.Join(pos, " "))
	if question == "" {
		return fmt.Errorf("question must not be empty")
	}

	absDir, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	state, err := config.LoadSessionState(absDir)
	if err != nil {
		return err
	}
	cfg, err := config.LoadUserConfig()
	if err != nil {
		return err
	}
	client := api.NewClient(cfg.APIURL, cfg.Token)

	det := agentdetect.Detect(envOpts.Env, envOpts.StdinIsTTY, envOpts.StdoutIsTTY)
	resp, err := client.Ask(state.SessionID, api.AskRequest{
		Question:       question,
		RoleSlot:       *role,
		AskedVia:       "cli",
		AskedBy:        det.AskedBy,
		AskedBySignals: det.Signals,
	})
	if err != nil {
		return err
	}

	_ = config.AppendLocalQA(absDir, map[string]any{
		"qa_id":            resp.QAID,
		"ts":               resp.TS,
		"role_slot":        resp.RoleSlot,
		"persona_name":     resp.PersonaName,
		"persona_title":    resp.PersonaTitle,
		"question":         resp.Question,
		"answer":           resp.Answer,
		"asked_by":         resp.AskedBy,
		"asked_by_signals": det.Signals,
	})

	p := printer(stdout, envOpts)
	p.Blank()
	p.Quote(p.Bold(resp.PersonaName)+p.Dim(" · "+resp.PersonaTitle), resp.Answer)
	p.Blank()
	return nil
}

func cmdHint(args []string, stdout io.Writer, envOpts EnvOptions) error {
	fs := flag.NewFlagSet("hint", flag.ContinueOnError)
	level := fs.Int("level", 0, "Optional hint level (1, 2, or 3)")
	dir := fs.String("dir", ".", "Mission directory")
	if err := fs.Parse(reorderArgs(args, map[string]bool{})); err != nil {
		return err
	}

	absDir, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	state, err := config.LoadSessionState(absDir)
	if err != nil {
		return err
	}
	cfg, err := config.LoadUserConfig()
	if err != nil {
		return err
	}
	client := api.NewClient(cfg.APIURL, cfg.Token)

	var req api.HintRequest
	if *level > 0 {
		lvl := *level
		req.Level = &lvl
	}
	resp, err := client.Hint(state.SessionID, req)
	if err != nil {
		return err
	}
	p := printer(stdout, envOpts)
	p.Blank()
	p.Quote(p.Bold(fmt.Sprintf("Hint · level %d of 3", resp.Level))+p.Dim(" · a question to think about, not the answer"), resp.Text)
	if resp.Level < 3 {
		p.Blank()
		p.Note(fmt.Sprintf("Still stuck? `aisdlc hint --level %d` points closer.", resp.Level+1))
	}
	p.Blank()
	return nil
}

// cmdConsent records (or changes) the learner's answer to uploading redacted agent transcripts for this mission.
func cmdConsent(args []string, stdin io.Reader, stdout io.Writer, envOpts EnvOptions) error {
	fs := flag.NewFlagSet("consent", flag.ContinueOnError)
	yes := fs.Bool("yes", false, "Upload redacted agent transcripts with your submission")
	no := fs.Bool("no", false, "Do not upload agent transcripts")
	dir := fs.String("dir", ".", "Mission directory")
	if err := fs.Parse(reorderArgs(args, map[string]bool{"yes": true, "no": true})); err != nil {
		return err
	}
	if *yes && *no {
		return fmt.Errorf("use either --yes or --no, not both")
	}
	absDir, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	state, err := config.LoadSessionState(absDir)
	if err != nil {
		return err
	}
	agent := askedByAgent(envOpts)
	switch {
	case *no:
		setTranscriptConsent(state, false)
	case agent:
		return fmt.Errorf("transcript consent must come from you, not your coding agent: run `aisdlc consent` in your own terminal")
	case *yes:
		setTranscriptConsent(state, true)
	case envOpts.StdinIsTTY && envOpts.StdoutIsTTY:
		setTranscriptConsent(state, promptTranscriptConsent(stdin, printer(stdout, envOpts)))
	default:
		return fmt.Errorf("no terminal to ask in; run `aisdlc consent --yes` or `aisdlc consent --no`")
	}
	if err := config.SaveSessionState(absDir, state); err != nil {
		return err
	}
	p := printer(stdout, envOpts)
	if *state.TranscriptConsent {
		p.Success("Saved: your redacted agent transcripts will be uploaded with your submission.")
	} else {
		p.Success("Saved: no agent transcripts will be uploaded.")
	}
	return nil
}

func cmdSubmit(args []string, stdin io.Reader, stdout io.Writer, envOpts EnvOptions) error {
	fs := flag.NewFlagSet("submit", flag.ContinueOnError)
	dir := fs.String("dir", ".", "Mission directory")
	var transcriptSpecs stringSliceFlag
	fs.Var(&transcriptSpecs, "transcript", "A coding-agent chat to upload (repeatable): a path, or agent:format:path. For an "+
		"agent other than "+autoTranscriptAgents+": Markdown with \"## User\" / \"## Assistant\" headings, or JSONL "+
		"with role and content per line")
	consentTranscripts := fs.Bool("consent-transcripts", false, "Explicitly consent to uploading redacted transcripts after preview")
	noSimLog := fs.Bool("no-sim-log", false, "Do not upload .aisdlc/sim-activity.jsonl")
	if err := fs.Parse(reorderArgs(args, map[string]bool{
		"consent-transcripts": true,
		"no-sim-log":          true,
	})); err != nil {
		return err
	}

	absDir, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	state, err := config.LoadSessionState(absDir)
	if err != nil {
		return err
	}
	cfg, err := config.LoadUserConfig()
	if err != nil {
		return err
	}

	// Verify SOLUTION.md exists and has substantive learner content
	solPath := filepath.Join(absDir, "SOLUTION.md")
	solBytes, err := os.ReadFile(solPath)
	if err != nil {
		return fmt.Errorf("SOLUTION.md is required before submitting (%w)", err)
	}
	solText := strings.TrimSpace(string(solBytes))
	cleanedSol := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(solText, "# Solution", ""), SolutionTemplateMarker, ""))
	if cleanedSol == "" {
		return fmt.Errorf("SOLUTION.md is still empty or unchanged from template; please document your root-cause diagnosis and fix before submitting")
	}

	// Determine head commit and git diff patch relative to base_commit
	headCommit, err := gitOutput(absDir, "rev-parse", "HEAD")
	if err != nil || len(headCommit) != 40 {
		headCommit = state.BaseCommit
	}
	// The patch is the working tree against base_commit: commits, staged and unstaged changes and files added with
	// `git add`, i.e. the code the learner ran. A new file git does not know about is not in it, and a solution that
	// imports one does not start in the evaluator (0.5.2), so untracked files stop the submit until the learner says.
	untracked, err := untrackedFiles(absDir, transcriptSpecs)
	if err != nil {
		return err
	}
	if len(untracked) > 0 {
		return fmt.Errorf("%s", untrackedMessage(untracked))
	}
	patchText, err := gitOutputRaw(absDir, "diff", "--binary", state.BaseCommit)
	if err != nil {
		return fmt.Errorf("git diff against base commit %s failed: %w", state.BaseCommit[:8], err)
	}
	if strings.TrimSpace(patchText) == "" {
		return fmt.Errorf("git diff against base commit %s is empty; save your changes before running `aisdlc submit`", state.BaseCommit[:8])
	}

	// Discover transcripts and enforce Rule 10: redaction preview + explicit consent. Consent comes from --consent-transcripts,
	// else the answer stored at `aisdlc start` / `aisdlc consent`, else a prompt when a human is at the terminal.
	// A stored "no" stops only the automatic discovery; transcripts the learner names still get the preview and a prompt.
	stored := state.TranscriptConsent
	consented := *consentTranscripts || (stored != nil && *stored)
	specs := []string(transcriptSpecs)
	auto := make(map[string]bool)
	since, _ := time.Parse(time.RFC3339, state.StartedAt)
	if consented || stored == nil {
		for _, p := range redact.ClaudeCodeSessionFiles(absDir, since) {
			auto[p] = true
			specs = append(specs, "claude-code:claude-code-jsonl:"+p)
		}
		for _, p := range redact.CodexSessionFiles(absDir, since) {
			auto[p] = true
			specs = append(specs, "codex-cli:codex-jsonl:"+p)
		}
		for _, p := range redact.CopilotSessionFiles(absDir, since) {
			auto[p] = true
			specs = append(specs, "copilot-cli:copilot-events-jsonl:"+p)
		}
		for _, p := range redact.CursorSessionFiles(absDir, since) {
			auto[p] = true
			specs = append(specs, "cursor:cursor-jsonl:"+p)
		}
		for _, p := range redact.OpenCodeTranscripts(absDir, since) {
			auto[p] = true
			specs = append(specs, "opencode:"+redact.EventsFormat+":"+p)
		}
		for _, p := range redact.GeminiTranscripts(absDir, since) {
			auto[p] = true
			specs = append(specs, "gemini-cli:"+redact.EventsFormat+":"+p)
		}
		for _, p := range redact.OpenHandsTranscripts(absDir, since) {
			auto[p] = true
			specs = append(specs, "openhands:"+redact.EventsFormat+":"+p)
		}
		for _, p := range redact.AntigravityTranscripts(absDir, since) {
			auto[p] = true
			specs = append(specs, "antigravity:"+redact.EventsFormat+":"+p)
		}
		for _, p := range redact.PiTranscripts(absDir, since) {
			auto[p] = true
			specs = append(specs, "pi:"+redact.EventsFormat+":"+p)
		}
	}
	candidates, err := redact.DiscoverTranscripts(absDir, specs, since)
	if err != nil {
		return err
	}
	named := 0 // transcripts in .aisdlc/transcripts/ or passed with --transcript
	for _, c := range candidates {
		if !auto[c.Path] {
			named++
		}
	}

	p := printer(stdout, envOpts)
	p.Title("Submit "+state.InstanceID, absDir)
	uploads := make([]api.TranscriptUpload, 0, len(candidates))
	if len(candidates) == 0 {
		if stored != nil && !*stored {
			p.Success("Agent transcripts: not uploaded, as you chose (change with `aisdlc consent --yes`).")
		} else {
			p.Warning("No agent transcripts found for this mission folder, so how you worked with your agent will be " +
				"\"not observed\": your report can't score or coach it.")
			p.Blank()
			p.Para("Sessions of " + autoTranscriptAgents + " are found by themselves.")
			printManualTranscriptHelp(p)
			p.Para("To include it, add the chat and submit again.")
		}
	} else {
		saved, err := saveRedactedTranscripts(absDir, candidates)
		if err != nil {
			return err
		}
		var file strings.Builder
		printRedactionPreview(ui.Plain(&file), candidates, saved)
		previewPath := filepath.Join(absDir, ".aisdlc", "transcript-preview.txt")
		if err := os.WriteFile(previewPath, []byte(file.String()), 0o600); err != nil {
			return fmt.Errorf("write redaction preview: %w", err)
		}
		printRedactionPreview(p, candidates, saved)
		p.Blank()
		p.Note("Redaction preview saved to " + previewPath)

		if !consented {
			switch {
			case envOpts.StdinIsTTY:
				p.Blank()
				p.Ask("Do you consent to uploading the redacted transcript(s) previewed above?")
				line, _ := bufio.NewReader(stdin).ReadString('\n')
				ans := strings.ToLower(strings.TrimSpace(line))
				switch {
				case ans == "y" || ans == "yes":
					consented = true
				case named > 0:
					return fmt.Errorf("transcript upload declined; remove --transcript or re-run without transcripts")
				default:
					p.Note("Not uploading the transcript(s) above.")
				}
			case named > 0:
				return fmt.Errorf("transcripts found but no interactive TTY for consent; review the redaction preview above and re-run with `--consent-transcripts`")
			default:
				// Found on our own, with no answer yet and nobody to ask (e.g. the agent ran submit): submit without them
				p.Warning("Not uploading the transcript(s) above: no consent recorded. Next time, run `aisdlc consent` in your terminal before you submit.")
			}
		}

		if consented {
			for _, c := range candidates {
				if c.Redacted == "" {
					continue // nothing left once the agent's own entries are dropped
				}
				uploads = append(uploads, api.TranscriptUpload{
					Agent:              c.Agent,
					Format:             c.Format,
					Consent:            true,
					RedactionPreviewed: true,
					Content:            c.Redacted,
				})
			}
		}
	}

	// A Benchmark score includes how you worked with your agent, so it needs a transcript (the API refuses too)
	if state.Mode == "benchmark" && len(uploads) == 0 {
		return fmt.Errorf("benchmark submissions need your coding agent's transcript: how you worked with your agent is " +
			"part of the score. Run `aisdlc consent --yes` in your own terminal, or add the chat (see above), and submit again")
	}

	// Check local simulator reproduction log (.aisdlc/sim-activity.jsonl, D15b)
	var simLog *api.SimActivityLogUpload
	if !*noSimLog {
		simLogPath := filepath.Join(absDir, ".aisdlc", "sim-activity.jsonl")
		if simBytes, err := os.ReadFile(simLogPath); err == nil && len(bytesTrimSpace(simBytes)) > 0 {
			simLog = &api.SimActivityLogUpload{
				Consent: true,
				Content: string(simBytes),
			}
			p.Blank()
			p.Success(fmt.Sprintf("Including the local simulator activity log (.aisdlc/sim-activity.jsonl, %s)", humanBytes(len(simBytes))))
		}
	}

	client := api.NewClient(cfg.APIURL, cfg.Token)
	resp, err := client.Submit(api.CreateSubmissionRequest{
		SessionID:      state.SessionID,
		HeadCommit:     headCommit,
		Patch:          patchText,
		SolutionMD:     &solText,
		CLIVersion:     config.Version,
		Transcripts:    uploads,
		SimActivityLog: simLog,
	})
	if err != nil {
		return err
	}

	p.Blank()
	p.Success(fmt.Sprintf("Submission %s queued", p.Bold(resp.SubmissionID)))
	p.Note(fmt.Sprintf("job %s · status %s", resp.JobID, resp.Status))
	web := webBaseURL(cfg.APIURL, cfg.WebURL, envOpts.Env["AISDLC_WEB_URL"])
	if len(resp.DebriefQuestions) > 0 {
		p.Section("Next: answer three questions to get your report")
		qs := make([]string, len(resp.DebriefQuestions))
		for i, q := range resp.DebriefQuestions {
			qs[i] = q.Question
		}
		p.Numbered(qs...)
		p.Blank()
		if web != "" {
			p.Para("Answer them in your own words on " + p.Accent(web+"/submissions/"+resp.SubmissionID) + ", or here:")
		} else {
			p.Para("Answer them here:")
		}
		p.Command(fmt.Sprintf("aisdlc debrief %s --answer \"1=...\" --answer \"2=...\" --answer \"3=...\"", resp.SubmissionID))
	}
	p.Section("Then")
	if len(resp.DebriefQuestions) > 0 {
		p.Para("Once you have answered and a person has reviewed the report, read it:")
	} else {
		p.Para("When the evaluation is done, read your report:")
	}
	p.Command("aisdlc report " + resp.SubmissionID)
	p.Blank()
	return nil
}

func cmdDebrief(args []string, stdout io.Writer, envOpts EnvOptions) error {
	fs := flag.NewFlagSet("debrief", flag.ContinueOnError)
	var rawAnswers stringSliceFlag
	fs.Var(&rawAnswers, "answer", "Debrief answer in the form '<number>=<text>' (repeatable)")
	if err := fs.Parse(reorderArgs(args, map[string]bool{})); err != nil {
		return err
	}
	pos := fs.Args()
	if len(pos) < 1 {
		return fmt.Errorf("missing <submission_id> argument")
	}
	submissionID := pos[0]
	if len(rawAnswers) == 0 {
		return fmt.Errorf("answer all three questions: --answer '1=...' --answer '2=...' --answer '3=...'")
	}

	answers := make([]api.DebriefAnswer, 0, len(rawAnswers))
	for _, item := range rawAnswers {
		k, v, ok := strings.Cut(item, "=")
		if !ok {
			return fmt.Errorf("invalid --answer %q; expected '<number>=<text>'", item)
		}
		num, err := strconv.Atoi(strings.TrimSpace(k))
		if err != nil || num < 1 || num > 3 {
			return fmt.Errorf("invalid question number %q; must be 1, 2, or 3", k)
		}
		answers = append(answers, api.DebriefAnswer{
			Number: num,
			Answer: strings.TrimSpace(v),
		})
	}

	cfg, err := config.LoadUserConfig()
	if err != nil {
		return err
	}
	client := api.NewClient(cfg.APIURL, cfg.Token)
	resp, err := client.SubmitDebrief(submissionID, answers)
	if err != nil {
		return err
	}
	p := printer(stdout, envOpts)
	p.Blank()
	p.Success(fmt.Sprintf("Debrief recorded for submission %s", p.Bold(submissionID)))
	p.Note(fmt.Sprintf("status %v", resp["status"]))
	p.Section("Next")
	p.Para("When a person has reviewed the report, read it:")
	p.Command("aisdlc report " + submissionID)
	p.Blank()
	return nil
}

// agentLocalDirs hold a coding agent's own settings in the workspace (e.g. Claude Code's .claude/settings.local.json),
// never part of a solution: untracked files there neither stop a submit nor go up with it.
var agentLocalDirs = []string{".claude/", ".codex/", ".cursor/", ".gemini/", ".opencode/", ".openhands/", ".pi/"}

// untrackedFiles lists the files in dir git does not know about and does not ignore (.gitignore, .git/info/exclude),
// outside agentLocalDirs and other than the transcripts named with --transcript (they go up as transcripts).
func untrackedFiles(dir string, transcriptSpecs []string) ([]string, error) {
	raw, err := gitOutputRaw(dir, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, fmt.Errorf("git ls-files: %w", err)
	}
	named := map[string]bool{}
	for _, spec := range transcriptSpecs {
		_, _, p := redact.InferAgentAndFormat(spec)
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p) // as redact.DiscoverTranscripts reads it
		}
		if rel, err := filepath.Rel(dir, p); err == nil {
			named[filepath.ToSlash(rel)] = true
		}
	}
	var out []string
	for _, f := range strings.Split(raw, "\x00") {
		if f == "" || named[f] || slices.ContainsFunc(agentLocalDirs, func(d string) bool { return strings.HasPrefix(f, d) }) {
			continue
		}
		out = append(out, f)
	}
	return out, nil
}

const untrackedShown = 20

func untrackedMessage(files []string) string {
	var b strings.Builder
	b.WriteString("these new files are not known to git, so they would not be submitted:\n\n")
	for i, f := range files {
		if i == untrackedShown {
			fmt.Fprintf(&b, "  … and %d more (git status lists them)\n", len(files)-untrackedShown)
			break
		}
		fmt.Fprintf(&b, "  %s\n", f)
	}
	b.WriteString("\nAdd the ones that are part of your solution (git add <file>, or git add -A for all), and delete the " +
		"others or list them in .git/info/exclude; then run `aisdlc submit` again. Without them your code may not " +
		"even start in the evaluator.")
	return b.String()
}

func runGit(dir string, args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func gitOutput(dir string, args ...string) (string, error) {
	raw, err := gitOutputRaw(dir, args...)
	return strings.TrimSpace(raw), err
}

func gitOutputRaw(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func bytesTrimSpace(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}

func countList(counts map[string]int) string {
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if counts[keys[i]] != counts[keys[j]] {
			return counts[keys[i]] > counts[keys[j]]
		}
		return keys[i] < keys[j]
	})
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s %d", k, counts[k])
	}
	return strings.Join(parts, ", ")
}

func humanBytes(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}

// SimActivityLog is where the local provider simulator appends what it did; `submit` uploads it with consent.
const SimActivityLog = ".aisdlc/sim-activity.jsonl"

// prepareSimActivityLog creates the simulator's activity log, writable by everyone. The simulator container runs as
// its own user (uid 10001) and mounts .aisdlc/, which belongs to the learner; on Linux (and in the browser workspace)
// it could not create the file and failed every request with a 500. Docker Desktop on macOS and Windows hid this.
func prepareSimActivityLog(missionDir string) error {
	path := filepath.Join(missionDir, filepath.FromSlash(SimActivityLog))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o666)
	if err != nil {
		return fmt.Errorf("create %s: %w", SimActivityLog, err)
	}
	if err := f.Close(); err != nil {
		return err
	}
	// The umask would otherwise leave it 0644
	return os.Chmod(path, 0o666)
}
