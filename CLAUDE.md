# term

A GPU-accelerated terminal emulator written in Go, macOS-first (Linux next).

**v1 target:** a single-pane terminal with complete modern protocol support —
truecolor and 256/16 colors, wide chars and emoji, styled underlines, all
practical OSC codes, mouse reporting, bracketed paste, synchronized output and
scrollback. Tabs, splits, search and copy mode are v2.

## Commands

| Command | Purpose |
|---|---|
| `make build` | build `bin/term` |
| `make run` | run from source |
| `make test` | unit + golden tests |
| `make test-race` | suite under the race detector |
| `make bench` | parser/renderer benchmarks |
| `make lint` | golangci-lint (v2 config) |
| `make fmt` / `make fmt-check` | gofumpt + goimports check |
| `make fuzz-short` | 30s parser fuzz run |
| `make conformance` | protocol conformance fixtures |
| `go test ./vt/... -update` | regenerate golden screens — review the diff |

## Layout

```
cmd/term/          entrypoint: flags, config load, app bootstrap
vt/                PUBLIC, pure terminal core: parser, screen, modes, OSC handlers
internal/pty/      PTY spawn, resize, child lifecycle
internal/session/  one terminal session: PTY + vt.Screen + write-back
internal/render/   backend-agnostic Renderer interface, glyph atlas, damage
internal/render/gio/  Gio backend (v1)
internal/input/    key/mouse encoding, kitty protocol, IME
internal/ui/       windows, keymap dispatch (tabs/splits in v2)
internal/config/   TOML -> typed config, themes, keymap
internal/platform/ ALL cgo and OS-specific glue
docs/              architecture, protocol matrix, testing, security, ADRs
testdata/          conformance fixtures and golden screens
```

## Invariants (do not break)

1. **`vt/` is pure.** No UI, no OS APIs, no `time`, no goroutines, no file or
   network I/O. One goroutine calls into it at a time; it returns state and
   response bytes. This is what makes conformance testing and reuse possible.
2. **Every sequence is documented and tested.** Add a row to
   `docs/PROTOCOL.md` and a golden test in the same change. Never mark a
   sequence supported without a test that names it.
3. **cgo is quarantined.** Only `internal/platform/**` and
   `internal/render/<backend>/**` may import C or platform frameworks.
4. **No panics in `vt`.** Return errors; wrap with `%w`. Panics are reserved for
   programmer errors in app code and are never reachable from terminal input.
5. **Hot paths do not allocate per byte or per cell.** Parse into reusable
   buffers; measure with `make bench` before optimizing and include before/after
   numbers in the PR.
6. **Golden updates are reviewed.** `-update` is for producing a diff, not for
   making tests pass. Read the diff; it is the protocol's source of truth.
7. **Terminal output is untrusted.** All OSC/DCS side effects go through the
   policy in `docs/SECURITY.md` (clipboard, hyperlinks, notifications, images).
8. **Public API in `vt/` is a product.** Document exported identifiers and
   prefer additive changes; see ADR 0001.

## Workflow

- Before every commit: `make fmt lint test`.
- Parser, screen or OSC change: add/extend a golden test, add the
  `docs/PROTOCOL.md` row, run `make fuzz-short`.
- Renderer change: run `make bench` and paste before/after into the PR.
- Architectural changes: new ADR in `docs/adr/` before the code.
- Commits: Conventional Commits (`feat(vt): ...`, `fix(render): ...`).

## Gotchas

- A wide character occupies two cells: the second is a continuation cell. Never
  render or copy it independently; edits must clear both halves.
- Grapheme clusters (ZWJ emoji, combining marks, flags) can span several runes;
  a cell stores a cluster, not a rune, when mode 2027 is enabled.
- Synchronized output (DECSET 2026) means "do not present until reset": buffer
  damage, do not drop it.
- macOS: `Option` defaults to Alt; `Cmd` belongs to the app. Keyboard protocol
  negotiation (kitty/modifyOtherKeys) must happen before encoding.
- Resize is three operations that must stay consistent: `vt.Screen.Resize`,
  `pty.Setsize`, and the renderer's glyph metrics.

## Docs

- @docs/ARCHITECTURE.md — layers, threading, data flow
- @docs/PROTOCOL.md — supported-sequence matrix (source of truth)
- @docs/TESTING.md — golden/fuzz/conformance workflow
- @docs/SECURITY.md — OSC 52/8, images, paste policy
- @docs/ROADMAP.md — milestones
- @docs/adr/ — recorded decisions
