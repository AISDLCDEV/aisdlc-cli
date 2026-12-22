# AGENTS.md: working on aisdlc-cli

Instructions for coding agents and people changing this repository. User documentation is in [README.md](README.md).

`aisdlc` is the AISDLC.DEV learner CLI: a single static Go binary (`login`, `start`, `consent`, `brief`, `images`,
`ask`, `hint`, `submit`, `debrief`, `report`). It talks to the AISDLC.DEV API. It never scores anything, and it holds no
mission content.

## Rules

1. **Upload nothing outside the mission folder and the transcripts the learner consented to.** Untracked files are
   never included automatically: `submit` stops and lists them.
2. **Transcripts go up only after redaction, a preview and consent.** Never weaken a redaction rule, skip the preview,
   or let a coding agent give consent (an agent may answer "no", never "yes"). Changes to what is read or uploaded need
   tests that prove what is left out.
3. **Never read agents' credentials or settings.** Read only the files and fields listed under "Transcript readers".
   Where an agent keeps secrets beside its sessions (OpenHands' `meta.json`, pi's `auth.json`, OpenCode's database,
   Antigravity's conversation databases), don't open them.
4. **The client is not trusted.** Anything the CLI reports (`asked_by`, transcripts, telemetry) is evidence or a label
   for the server, never a gate. Don't add client-side checks that pretend otherwise.
5. **Test data is made up.** Fixtures use invented missions, people, sessions and fake keys. Never commit a real
   transcript, a real mission's content or a real secret. Shape a fake key so secret scanners don't flag it (split the
   string).
6. **Standard library only**, `CGO_ENABLED=0`. A new dependency needs a strong reason in the PR.
7. **Tests with every change.** `go test ./...`, `gofmt -s` and `go vet ./...` (also with `GOOS=windows`) must pass.

## Behaviour

- **`login`:** device-code approval (`/v1/auth/cli/{start,poll}`). Opens the browser at the approval page with the
  code filled in, except over SSH, on Linux without a display, or with `--no-browser` / `AISDLC_NO_BROWSER`. The user
  still checks the code and approves. `--token` and `--dev-email` are for local development servers.
- **API calls:** a note on stderr when the server takes over 3 s (it may be starting up); 120 s timeout. The API URL
  comes from `login --api-url` (saved in `~/.config/aisdlc/config.json`), else `AISDLC_API_URL`, else
  `https://api.aisdlc.dev` (`config.DefaultAPIURL`). `AISDLC_TOKEN` wins over the saved token.
- **`start`:**
  - Refuses a folder that already holds a session or isn't empty.
  - Asks the transcript question first (below).
  - Downloads the signed bundle and verifies its SHA-256, then clones the repository at the base commit. The
    repository's own `.aisdlc/` is merged in, never nested.
  - Records `.aisdlc/session.json` and creates `.aisdlc/sim-activity.jsonl` with mode 0666 (the simulator container
    appends to it as another user).
  - Writes `MISSION.md` from the briefing (git-excluded through `.git/info/exclude`, like `.aisdlc/`). Prints only what
    the briefing contains; never add orientation of your own.
  - A start that fails later removes the folder it created. `--session ID` joins a session the API created (a
    browser-mode workspace) instead of starting one.
- **Simulator images:** the API returns a pull-only registry login for the session. `start` writes
  `docker-compose.override.yml` (git-excluded), pointing each service whose image starts with `rewrite.from` at the same
  name and digest under `rewrite.to`, then runs `docker login --password-stdin`. The password is never printed or saved
  by the CLI; `.aisdlc/session.json` records only the registry and expiry. A just-issued password the registry refuses
  is retried for about 80 s. `aisdlc images` renews the login. Docker not running at `start` is reported, not an error.
- **`ask`:** sends the question, prints the answer and appends it to `.aisdlc/qa.jsonl`. Labels `asked_by`:
  `agent-env-var` when a known coding-agent variable is set (`internal/agentdetect`), `no-tty` when stdin or stdout
  isn't a terminal, else `human`. It labels, never blocks.
- **`hint`:** a Socratic question at level 1–3; the server refuses in Benchmark mode.
- **`submit`:**
  - Needs a `SOLUTION.md` that isn't the template, and stops on untracked files (outside the agents' own settings
    folders, `agentLocalDirs`).
  - Sends `git diff --binary <base>` of the working tree, `SOLUTION.md`, the head commit, the CLI version and, unless
    `--no-sim-log`, the simulator log. Then transcripts, below.
  - Benchmark mode stops before uploading when no transcript would go up.
- **Transcript consent:** `start` asks once, after explaining what is uploaded, when a human is at the terminal (no
  agent variable; stdin and stdout are terminals). `--consent-transcripts` / `--no-transcripts` answer up front;
  `aisdlc consent [--yes|--no]` changes the answer, kept as `transcript_consent` in `.aisdlc/session.json`. At
  `submit`, a stored yes or `--consent-transcripts` uploads without asking (so the agent can submit). A stored no skips
  found sessions. With no answer, a terminal prompts; otherwise found sessions are left out and the submit goes ahead.
- **`debrief` / `report`:** answers the three post-submission questions; prints the report (score, skills by group,
  not-observed items, findings, coaching, next step) and a link to the web report (`AISDLC_WEB_URL`, else the web app
  the login went to, else `localhost:3000` for a local API). `--json` prints the response unchanged.

## Transcript readers

Each reader finds the agent's sessions for the mission folder written since the session's `started_at`, and keeps
only the conversation. Entries timed before `started_at` are dropped (`redact.DropBefore`): a session file can hold an
earlier conversation in the same folder.

| Agent (`agent` name) | Code | Format uploaded |
|---|---|---|
| Claude Code (`claude-code`) | `redact.go` | its JSONL: `user`, `assistant`, `system` entries |
| Codex (`codex-cli`) | `codex.go` | `codex-jsonl`: session meta, messages, tool calls and output |
| GitHub Copilot (`copilot-cli`) | `copilot.go` | `copilot-events-jsonl`: session start, messages, tool start and completion |
| Cursor (`cursor`) | `cursor.go` | `cursor-jsonl` |
| OpenCode (`opencode`) | `opencode.go` | shared format, via `opencode session list/export` |
| Gemini CLI (`gemini-cli`) | `gemini.go` | shared format; replays the chat file's records, the last copy of each wins |
| OpenHands Agent Canvas (`openhands`) | `openhands.go` | shared format; matched by `base_state.json`'s `workspace.working_dir` only |
| Antigravity (`antigravity`) | `antigravity.go` | shared format; the folder is inferred from tool-argument paths, as its databases are never opened |
| pi (`pi`) | `pi.go` | shared format; matched by the session header's `cwd` |

- **Shared format** (`redact/events.go`, format slug `aisdlc-events-jsonl`): one transcript event per line, following
  the AISDLC.DEV `runtime/transcript-event` schema 0.1. Fields: `schema_version`, `ts`, `session`, `agent_version`,
  `actor` (`human`, `agent`, `tool`), `kind` (`session_start`,
  `user_prompt`, `agent_message`, `command`, `file_read`, `file_edit`, `plan`, `tool_call`, `tool_result`), `text`,
  `tool`, `command`, `files`, `exit_code`.
- **Converted files:** readers that convert write to `.aisdlc/agent-sessions/<agent>-<id>.jsonl` (0600, git-ignored).
  `MarshalEvents` cuts fields to the schema's limits (tool output to 2,000 characters).
- **Shell edits:** `redact.ShellEditedFiles` turns shell commands that write files (`cat > f <<EOF`, `tee`, `sed -i`,
  `apply_patch`, Python or Node scripts that open files for writing, `rm`) into a `file_edit` beside the `command`.
  Agents often edit this way.
- **Always left out:** reasoning and thinking, system prompts, injected context, token and model details, and settings.
- **Redaction** (`redact.go`): secrets (key patterns), real email addresses (not `.example` / `.test`,
  `noreply@anthropic.com`, `git@github.com`), account and organisation IDs, the user name (4+ characters, whole word)
  and the host name. The home folder becomes `~`.
- **Preview** (`cli/preview.go`): per transcript, where it was read from, where the exact upload is saved
  (`.aisdlc/transcripts-redacted/`), what was left out, and every secret and email redaction by line. It is also saved
  to `.aisdlc/transcript-preview.txt`.
- **Added by hand:** files in `.aisdlc/transcripts/` or `--transcript [agent:format:]path`. The agent comes from the
  file name, else `other`; `.md` / `.txt` are `markdown` (`## User` / `## Assistant`).
- **Agent lists:** `autoTranscriptAgents` and `printManualTranscriptHelp` (`cli/app.go`) are the wording shown to
  users. Keep the list of agents there in step with the table above.

### Adding an agent

1. Use a real session of the agent, run in a mission folder, to learn the format, and note the agent's version. Commit
   only a made-up fixture shaped like it, never the real file.
2. Add `internal/redact/<agent>.go`, returning that agent's sessions for the mission folder and converting each to the
   shared format (`TranscriptEvent`, `MarshalEvents`). Read as little as possible: the folder match first, everything
   else only for matching sessions.
3. Leave out reasoning, system prompts, settings and anything that isn't the conversation. Test that they don't appear
   in the output.
4. Wire it into `submit`'s discovery in `cli/app.go`. Add the agent's folder to `agentLocalDirs` if it keeps settings
   in the project, and its environment variables to `internal/agentdetect` if its tool commands set any.
5. Update `autoTranscriptAgents`, the README's table and this file.

## Output

Every command prints through a `ui.Printer` (`internal/ui`, `printer(stdout, envOpts)`):
- a "◆" title, sections and aligned fields;
- wrapped paragraphs, with `code` spans shown as commands;
- ✓ / ! / ✗ status lines, quoted stakeholder answers and hints, and score bars in `report`.

Colour and wrapping (to the window, at most 88 columns) happen only in a terminal. `NO_COLOR`, `TERM=dumb` and old
Windows consoles turn them off; `FORCE_COLOR` turns colour on. Piped output, coding agents and tests get the same
layout as plain, unwrapped text, so tests can match phrases. Errors go to stderr as "✗ error: …".

## Layout

```
cmd/aisdlc/main.go               Entry point
internal/config/config.go        Login (~/.config/aisdlc/config.json), .aisdlc/session.json, Version
internal/agentdetect/detect.go   Coding-agent environment variables and TTY checks for `asked_by`
internal/api/client.go           HTTP client for the AISDLC.DEV API (verifies the bundle's SHA-256)
internal/cli/app.go              The commands
internal/cli/images.go           `aisdlc images`, the compose override and `docker login`
internal/cli/preview.go          The redaction preview; `brief`'s Markdown as text in a terminal
internal/cli/report.go           `aisdlc report`
internal/cli/browser.go          Opening the approval page at `login`
internal/redact/                 Transcript readers, the shared format, shell edits, redaction
internal/ui/                     Output formatting and terminal width
scripts/release.sh               Release archives for every OS and architecture, SHA256SUMS.txt, install.sh
scripts/install.sh               The installer served at aisdlc.dev/install.sh (checks the SHA-256)
```

## CI

`.github/workflows/ci.yml` runs on every push to `main` and every PR:
- tests on Linux and macOS, and a Windows build;
- `gofmt -s`, `go vet` (also for Windows) and `govulncheck`;
- the release build;
- gitleaks over the files and the PR's commits (the whole history on `main`), and a check that every PR commit has a `Signed-off-by` line.

`codeql.yml` runs code scanning. Go is pinned by the `toolchain` line in `go.mod`; raise it when Go releases a security
fix, because the standard library is built into every binary. A made-up secret in a test that gitleaks flags gets
`// gitleaks:allow` on its line, never a path allowlist.

## Releases

1. Bump `config.Version` (`internal/config/config.go`) and rename CHANGELOG.md's "Unreleased" heading to that version
   (`scripts/release-notes.sh VERSION` prints the section; the release fails without one).
2. Merge, then tag `main`: `git tag vX.Y.Z && git push origin vX.Y.Z`. The tag must equal `config.Version`.
3. `.github/workflows/release.yml` tests, runs `scripts/release.sh`, writes an SPDX SBOM, attests the archives'
   provenance and publishes the GitHub release. File names carry no version, so
   `https://github.com/AISDLCDEV/aisdlc-cli/releases/latest/download/<file>` always names the newest.
4. `AISDLCDEV/homebrew-tap` picks the release up by itself. It verifies each archive's checksum and attestation, then
   updates the Homebrew formula and the Scoop manifest.

Run the Release workflow by hand for a dry run: the same build, kept as a workflow artifact, with nothing published.

## Commands

- Test: `go test ./...`
- Format and vet: `test -z "$(gofmt -s -l .)" && go vet ./... && GOOS=windows go vet ./...`
- Build: `go build -o aisdlc ./cmd/aisdlc`
- Release build: `scripts/release.sh OUT_DIR [VERSION]` (needs `zip`). The version is `config.Version`; bump it for
  every release and add a `CHANGELOG.md` entry.
