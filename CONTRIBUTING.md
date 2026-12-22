# Contributing

Thanks for helping. Bug reports, fixes and support for more coding agents are all welcome.

## Before you start

- For anything larger than a small fix, open an issue first so we can agree on the approach.
- Read [AGENTS.md](AGENTS.md): the rules there (what may be read and uploaded, consent, made-up test data, standard
  library only) apply to every change.
- Security problems go to support@aisdlc.dev, not to an issue. See [SECURITY.md](SECURITY.md).

## Making a change

```sh
go test ./...
test -z "$(gofmt -s -l .)" && go vet ./... && GOOS=windows go vet ./...
```

- Add or update tests with every change. CI runs the same checks.
- Keep each PR to one change, with a message that says what changed and why.
- Update `README.md` and `AGENTS.md` when you change what a command does, what it reads or what it uploads.
- Add an entry under "Unreleased" in `CHANGELOG.md` for anything a user would notice.

## Adding a coding agent

See "Adding an agent" in [AGENTS.md](AGENTS.md). In short, a reader in `internal/redact/` finds the agent's sessions for
the mission folder and converts them to the shared transcript format. It leaves out anything that isn't the conversation,
and its tests use a made-up session shaped like a real one. Say in the PR which version of the agent you checked against.

We won't merge changes that read an agent's credentials or settings, upload anything without the redaction preview and
the learner's consent, or commit real transcripts.

## Sign your commits (DCO)

We use the [Developer Certificate of Origin](https://developercertificate.org/) instead of a contributor licence
agreement. Add a `Signed-off-by` line to every commit to certify that you wrote the change or have the right to submit
it under the project's licence:

```sh
git commit -s -m "Your message"
```

The line uses your `user.name` and `user.email`. A private address such as GitHub's noreply one is fine.

## Licence

Contributions are licensed under the [Apache License 2.0](LICENSE), as the rest of the project is.
