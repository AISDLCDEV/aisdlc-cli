# Security policy

## Reporting a vulnerability

Please report security problems privately, either to **support@aisdlc.dev** or through GitHub's "Report a
vulnerability" on this repository's Security tab. Don't open a public issue.

Include what you found, how to reproduce it, and the version (`aisdlc --version`) and operating system. We aim to
acknowledge a report within 5 working days and to keep you informed until it is fixed. We are happy to credit you in
the release notes if you'd like.

## In scope

- The CLI in this repository and the installer (`scripts/install.sh`, served at `aisdlc.dev/install.sh`).
- Anything that uploads data a user didn't consent to, gets past the redaction preview, or leaves a secret, email
  address or other personal detail in an uploaded transcript.
- Ways to make the CLI read files outside the mission folder and the agents' session files it documents.

Problems with the AISDLC.DEV service itself (the API at `api.aisdlc.dev` and the website) are welcome at the same
address.

## Supported versions

Only the latest release gets fixes. `curl -fsSL https://aisdlc.dev/install.sh | sh` installs it.
