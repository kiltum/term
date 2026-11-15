# Contributing

## Setup

Go 1.27+ and `make`. `make tools` installs golangci-lint and gofumpt.

## Before you open a PR

- `make fmt lint test` passes.
- Protocol changes include a `docs/PROTOCOL.md` row and a golden test.
- Parser changes include a fuzz seed if they touch tokenization.
- Hot-path changes include benchmark numbers.
- New decisions are recorded in `docs/adr/`.

## Commit messages

Conventional Commits: `feat(vt): add OSC 52 clipboard`,
`fix(render): clear both halves of a wide cell`.

## Scope

v1 is a single-pane terminal with full protocol support. Tabs, splits, search
and copy mode are post-v1; discuss before starting them.

## Code style

- `gofumpt`, tabs, errors wrapped with `%w`.
- Keep `vt` dependency-light and pure (see the invariants in `CLAUDE.md`).
- Prefer table tests and golden fixtures over mocks.
