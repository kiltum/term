# Contributing

## Setup

Go 1.27.3+ and `make`. `make tools` installs the pinned golangci-lint,
gofumpt and goimports versions.

## Before you open a PR

- `make fmt lint test` passes.
- Protocol changes include a `docs/PROTOCOL.md` row, a registered test in
  `vt/protocol_coverage_test.go`, and a golden test where screen state matters.
- Parser changes include a fuzz seed if they touch tokenization.
- Hot-path changes include benchmark numbers.
- New decisions are recorded in `docs/adr/`.

## Commit messages

Conventional Commits: `feat(vt): add OSC 52 clipboard`,
`fix(render): clear both halves of a wide cell`.

## Scope

v1 is a single-pane terminal with full protocol support. Tabs, splits, search
and the other completed M4 items have since landed as post-v1 work; vi-style
copy mode and the remaining ROADMAP M4 items are future. Discuss new work
before starting it.

## Code style

- `gofumpt`, tabs, errors wrapped with `%w`.
- Keep `vt` dependency-light and pure (see the invariants in `CLAUDE.md`).
- Prefer table tests and golden fixtures over mocks.
