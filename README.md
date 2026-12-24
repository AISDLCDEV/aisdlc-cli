# aisdlc: the AISDLC.DEV command line

[AISDLC.DEV](https://aisdlc.dev) is a flight simulator for AI-native software engineering. You bring your own coding
agent (Claude Code, Codex, Cursor, Copilot, Gemini CLI and others), work a realistic engineering mission on an
unfamiliar codebase, and get an evidence-based report on the outcome and on how you worked with the agent.

`aisdlc` is the tool you run on your machine for that. It starts a mission in a local folder, asks the mission's
stakeholders questions for you, gives hints, and submits your work. This repository is the whole CLI. Scoring, hidden
checks and mission content stay on AISDLC.DEV's servers. The CLI holds none of them.

## Install

macOS and Linux:

```sh
curl -fsSL https://aisdlc.dev/install.sh | sh
```

The script downloads the archive for your machine, checks its SHA-256 against `SHA256SUMS.txt` and puts `aisdlc` in
`~/.local/bin` (set `AISDLC_INSTALL_DIR` to change that). It needs no `sudo`.

Windows: download [aisdlc_windows_amd64.zip](https://aisdlc.dev/cli/aisdlc_windows_amd64.zip) (or
[arm64](https://aisdlc.dev/cli/aisdlc_windows_arm64.zip)) and put `aisdlc.exe` on your `PATH`.

Homebrew (macOS and Linux):

```sh
brew install aisdlcdev/tap/aisdlc
```

Scoop (Windows):

```powershell
scoop bucket add aisdlc https://github.com/AISDLCDEV/homebrew-tap
scoop install aisdlc
```

Every version is also on the [releases page](https://github.com/AISDLCDEV/aisdlc-cli/releases), with
`SHA256SUMS.txt`, an SPDX SBOM and build provenance. To check that an archive was built by this repository's release
workflow:

```sh
gh attestation verify aisdlc_darwin_arm64.tar.gz --repo AISDLCDEV/aisdlc-cli
```

From source (Go 1.22 or later; Go downloads the toolchain `go.mod` names):

```sh
go install github.com/aisdlcdev/aisdlc-cli/cmd/aisdlc@latest
```

## Use

```sh
aisdlc login                                  # approve this device in the browser
aisdlc start m001-pilot --stack java-spring   # the mission page shows the exact command
cd m001-pilot-java-spring
aisdlc ask "When can we deploy this?"        # a stakeholder answers
aisdlc hint                                   # a question to think about, not the answer
aisdlc submit                                 # shows what would be uploaded, then asks
aisdlc report <submission_id>
```

| Command | What it does |
|---|---|
| `login` | Signs in with a code you approve in the browser. `--api-url` points at another server. |
| `start` | Downloads the mission's signed bundle, checks its digest, clones the repository at the base commit, writes `MISSION.md` (git-ignored) and sets up the mission's simulator images. Refuses a folder that isn't empty. |
| `brief` | Fetches the briefing again and rewrites `MISSION.md`. |
| `images` | Renews the Docker login for the mission's simulator images. |
| `ask` | Asks a stakeholder a question. Answers are also kept in `.aisdlc/qa.jsonl`. |
| `hint` | A Socratic hint at `--level 1`, `2` or `3`. At most three per mission attempt. Not available in Benchmark mode. |
| `consent` | Changes your answer about uploading agent transcripts. |
| `submit` | Sends your changes (`git diff` against the base commit) and, with your consent, redacted agent transcripts. |
| `debrief` | Shows the page where you answer the three questions asked after a submission. The report needs them. |
| `report` | Prints your report. `--json` prints the server's response unchanged. |

Run `aisdlc --help` or `aisdlc <command> --help` for every flag.

## What `submit` reads and uploads

Everything below happens on your machine before anything is sent.

- **Your work:** `git diff --binary <base commit>` of the mission folder: commits, staged and unstaged changes and
  files you have `git add`-ed. Untracked files stop the submit with a list, so nothing (an `.env` file, say) goes up by
  accident.
- **`SOLUTION.md`**, the head commit, the CLI's version and the mission's simulator log (`.aisdlc/sim-activity.jsonl`;
  `--no-sim-log` leaves it out). Questions you asked with `ask` and `hint` already went to the server when you asked them.
- **Agent transcripts, only with your consent.** `aisdlc start` asks once; `aisdlc consent` changes the answer. A
  coding agent can answer "no" for you, never "yes". Without a transcript your report marks how you worked with the
  agent as "not observed" (Practice mode); Benchmark mode needs one.

Before uploading a transcript, `submit` keeps only the conversation, redacts it and shows a preview. The preview gives
each transcript's source file and size, what was left out and every redaction, line by line. It is also saved to
`.aisdlc/transcript-preview.txt`, and each transcript exactly as it would be uploaded goes in
`.aisdlc/transcripts-redacted/`. Redacted: API keys and other secrets, email addresses, account and organisation IDs,
your user name and computer name. Your home folder becomes `~`. Code, commands and file contents the agent saw stay
in, so check the saved copy for anything else you would not share.

The CLI finds these agents' sessions for the mission folder by itself (sessions written since `aisdlc start`):

| Agent | Where it looks | Left out |
|---|---|---|
| Claude Code | `$CLAUDE_CONFIG_DIR` or `~/.claude`, `projects/<folder>/*.jsonl` | the agent's own bookkeeping entries |
| Codex | `$CODEX_HOME` or `~/.codex`, `sessions/` and `archived_sessions/` | developer instructions, injected context, encrypted reasoning, token counts, settings |
| GitHub Copilot (CLI and VS Code agent mode) | `$COPILOT_HOME` or `~/.copilot`, `session-state/<id>/events.jsonl` | hooks, permissions, usage, system prompt, reasoning |
| Cursor | `~/.cursor/projects/<folder>/agent-transcripts/` | anything but the conversation |
| OpenCode | `opencode session list` / `opencode session export` (its database is never opened) | reasoning, step and compaction parts |
| Gemini CLI | `$GEMINI_CLI_HOME/.gemini` or `~/.gemini`, `tmp/<project>/chats/` | setup context, thoughts, info messages |
| OpenHands Agent Canvas | `$OPENHANDS_HOME` or `~/.openhands`, `agent-canvas/…/<id>/events/` (only `base_state.json`'s working folder is read from its settings) | thoughts, system prompt, state updates, user and host names |
| Antigravity (app and `agy`) | `~/.gemini/antigravity/brain/<id>/.system_generated/logs/` (its databases are never opened) | active document, local time, settings, thinking, system messages |
| pi | `$PI_CODING_AGENT_DIR` or `~/.pi/agent`, `sessions/<folder>/*.jsonl` (`auth.json` is never read) | system prompt, thinking, model changes, compaction summaries, token costs |

For any other agent, save the chat in `.aisdlc/transcripts/` (Markdown with `## User` / `## Assistant` headings, or
JSONL with `role` and `content`) or pass `--transcript agent:format:path`.

## Settings

| Variable | Effect |
|---|---|
| `AISDLC_API_URL` | The API to use (default `https://api.aisdlc.dev`; `login --api-url` saves one). |
| `AISDLC_TOKEN` | A token to use instead of `aisdlc login`. |
| `AISDLC_CONFIG_DIR` | Where the login is kept (default `~/.config/aisdlc`). |
| `AISDLC_WEB_URL` | The web app that `report` links to. |
| `AISDLC_NO_BROWSER` | Don't open the browser at `login` (as `--no-browser`). |
| `NO_COLOR`, `FORCE_COLOR` | Turn colour off or on. Output that isn't a terminal is always plain text. |

## Build and test

```sh
go test ./...
test -z "$(gofmt -s -l .)" && go vet ./...
go build -o aisdlc ./cmd/aisdlc
scripts/release.sh OUT_DIR        # every OS and architecture, SHA256SUMS.txt and install.sh (needs zip)
```

The CLI uses only Go's standard library and builds as a static binary (`CGO_ENABLED=0`).

## Contributing, security, licence

- [CONTRIBUTING.md](CONTRIBUTING.md): how to send a change, and how to add an agent.
- [SECURITY.md](SECURITY.md): report vulnerabilities privately to support@aisdlc.dev.
- Licensed under the [Apache License 2.0](LICENSE). "AISDLC.DEV" and its logo are trademarks; see
  [TRADEMARKS.md](TRADEMARKS.md).
