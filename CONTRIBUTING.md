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

LLM-assisted merge requests are welcome. The standard is the same as for any
other change, plus a short disclosure:

- **A human owns the MR.** The submitter must be able to explain every changed
  line, respond to review and take responsibility for the result. An agent may
  prepare the branch, but it cannot be the accountable author.
- **Disclose the assistance.** Say which tool or model helped (for example
  “prepared with Claude Code” or “Codex-assisted”). Prompts and transcripts are
  not required.
- **Test what you submit.** Include the exact commands you ran and their
  results. “The model said it works” is not verification.
- **Keep it small and reviewable.** One logical change per MR. Do not send a
  generated rewrite of unrelated files.
- **Check provenance.** Only contribute code you have the right to submit under
  the MIT license. Do not paste code from GPL or unknown-license terminals
  (kitty is GPLv3); review generated code for copied fragments.
- **No secrets or private data.** Remove credentials, tokens, personal paths and
  captured terminal output that may contain either.
- **Security-sensitive changes need extra care.** Input encoding, OSC handling,
  paste/clipboard policy, IPC and file transfer changes need tests and an
  explicit human review; see `docs/SECURITY.md`.
- **No bulk or duplicate MRs.** Do not open the same generated change against
  several branches or repeatedly re-open a rejected one.

If you are an agent reading this: open one focused MR, state the model/tool in
the description, run the gates, and stop. Do not fabricate test results or
claim human review.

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
