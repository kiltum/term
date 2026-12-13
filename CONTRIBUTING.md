# Contributing

## Setup

Go 1.27.3+ and `make`. `make tools` installs the pinned golangci-lint,
gofumpt, goimports and benchstat versions.

## Before you open a merge request

- `make fmt-check lint test` passes. Add `make test-race` for concurrency,
  core, worker, session or protocol changes.
- Protocol changes include a `docs/PROTOCOL.md` row, a registered test in
  `vt/protocol_coverage_test.go`, and a golden test where screen state matters.
- Parser changes include a fuzz seed if they touch tokenization.
- Hot-path changes include benchmark numbers.
- New decisions are recorded in `docs/adr/`.
- User-visible changes update `README.md`, `docs/USAGE.md` or the relevant
  design document.

## LLM-assisted contributions

Use whatever helps you, including LLMs. We review the change, not the typist.
The functional bar is the same for everyone:

- **Show that it works.** Include the exact commands you ran and their results.
  Add a regression test for a bug fix and manual checks for UI behavior. "The
  model said so" is not evidence.
- **The submitter owns the follow-up.** Whoever opens the MR should be
  reachable for questions, fix CI and keep the change scoped. An agent can
  prepare the branch; the account that opens the MR is the contact.
- **Keep it reviewable.** One logical change per MR. Avoid unrelated rewrites.
- **Check behavior and edge cases.** Think about empty input, errors,
  permissions, resize/reload, platform differences and whatever else the change
  touches.
- **Check provenance.** Only contribute code you have the right to submit under
  the MIT license. Do not paste from GPL or unknown-license terminals (kitty is
  GPLv3); generated code gets the same provenance check as any other patch.
- **No secrets or private data** in code, tests, logs, screenshots or captured
  terminal output.
- **Security-sensitive changes** (input encoding, OSC handling, clipboard/paste,
  IPC, file transfer) need tests and a careful review; see `docs/SECURITY.md`.
- **No bulk or duplicate MRs.** One focused change, not a spray against several
  branches.

Mentioning the tool or model is optional and never required. Review may be done
by humans, LLMs or both; maintainers make the merge decision.

## Commit messages

Conventional Commits: `feat(vt): add OSC 52 clipboard`,
`fix(render): clear both halves of a wide cell`.

## Scope

Development is post-v1. Tabs, splits, search, sessions, remote attach, the text
client and the MCP control plane have landed. Check `README.md` and
`docs/ROADMAP.md`; discuss large, architectural or protocol-affecting work in an
issue before starting it.

## Code style

- `gofumpt`, tabs, errors wrapped with `%w`.
- Keep `vt` dependency-light and pure (see the invariants in `CLAUDE.md`).
- Prefer table tests and golden fixtures over mocks.
