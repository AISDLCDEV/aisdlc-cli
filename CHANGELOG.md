# Changelog

Changes that users of `aisdlc` would notice. Versions follow `config.Version`.

## Unreleased

- The three questions asked after a submission are answered on the submission's page only, and the report needs them.
  `submit` and `debrief` show the link; `debrief --answer` is gone, because coding agents used it to answer for the
  developer.

## 0.6.2

- Published as open source under the Apache License 2.0.
- Releases on GitHub with SHA256SUMS.txt, an SPDX SBOM and build provenance attestations; installs with Homebrew
  (`brew install aisdlcdev/tap/aisdlc`) and Scoop.
- Built with Go 1.26.12: fixes two standard-library `net/http` vulnerabilities (GO-2026-7051, GO-2026-7052) that
  govulncheck finds in builds with Go 1.26.11.

## 0.6.1

- Readable output for every command: titles, sections, aligned fields, text wrapped to the terminal, colour in a
  terminal. Piped output and coding agents get the same layout as plain text.
- `brief` shows `MISSION.md` as formatted text in a terminal.
- `report` shows a score bar for each skill, grouped by layer.

## 0.6.0

- `submit` finds transcripts from OpenCode, Gemini CLI, OpenHands Agent Canvas, Antigravity and pi, as well as
  Claude Code, Codex, GitHub Copilot and Cursor.
- A shared transcript format (`aisdlc-events-jsonl`) for agents converted by the CLI.

## Earlier

Versions up to 0.5.2 were developed privately, before the repository was published.
