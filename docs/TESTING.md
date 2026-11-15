# Testing

## Test levels

| Level | What it proves | Where |
|---|---|---|
| Unit | parser tokens, screen operations, SGR/color math, OSC policy | `vt/**/*_test.go` |
| Golden screen | end-to-end behavior of byte scripts | `vt/testdata/golden/` |
| Fuzz | no panics/hangs, chunk-boundary independence | `vt` fuzz targets |
| Conformance | parity with xterm/vttest expectations | `vt/testdata/golden/conformance/` |
| Integration | PTY, signals, resize, child lifecycle | `internal/session/session_test.go` |
| Renderer | pixel colors, glyph presence, viewport, cursor blink | `internal/render/render_test.go` |
| Input | key/escape and mouse encoding | `internal/input/*_test.go` |
| Config | defaults, overrides, validation, theme application | `internal/config/config_test.go` |
| UI routing | Gio focus/filter delivery of EditEvent and keys | `internal/ui/ui_test.go` |
| Benchmarks | throughput, frame time and allocation regressions | `Benchmark*` |

## Golden screen tests

A golden test feeds bytes to a fresh screen and compares the serialized screen
plus emitted responses. The harness is `vt/harness_test.go`; tests create a
`term` with `newTerm(cols, rows)`, feed it, and call `checkGolden`:

```go
tm := newTerm(80, 24)
tm.write("\x1b[38;2;255;0;0mhello\x1b[0m")
checkGolden(t, "conformance/sgr", tm.dump())
```

The dump is deterministic text, designed to be reviewable:

```
size 80x24
cursor x=5 y=0 visible=true style=0 blink=false
modes appcursor=false ... wrap=true ...
row 0 "hello   " wrapped=false prompt=0
scrollback 0
events 0
reply ""
```

Rules:

- Run `go test ./vt -update` to regenerate; always read the diff before
  committing it.
- No timestamps, PIDs, random values or map iteration in dumps.
- One golden per protocol behavior; the test name matches the
  `docs/PROTOCOL.md` row.
- Goldens live in `vt/testdata/golden/`.

## Fuzzing

Targets:

- `FuzzParser` — arbitrary bytes must never panic, corrupt dimensions, or grow
  memory without bound.
- **Chunk invariance** — writing the same input in 1-byte, random-sized and
  whole-buffer chunks must produce identical screen state and responses.
- `FuzzOSC` — payload dispatch respects length caps and the security policy.

Run locally:

```sh
go test ./vt/... -run '^$' -fuzz FuzzParser -fuzztime 30s   # make fuzz-short
go test ./vt/... -run '^$' -fuzz FuzzParser -fuzztime 10m   # nightly
```

Committed seeds live in the fuzz target in `vt/fuzz_test.go`. A crash corpus
entry is a bug and must be committed with the fix.

## Conformance

- **vttest** (Thomas Dickey): build from source and run inside `term` once the
  UI exists (M3). Record its output as a manual checklist until automated.
- **esctest2** (iTerm2's suite): run against the app on macOS; failures are
  triaged into golden fixtures where possible.
- **Ported fixtures:** WezTerm, Ghostty and xterm test corpora may be adapted
  for the headless core. Record the source and license in
  `vt/testdata/conformance/PROVENANCE.md` when that directory is added.
- `TestConformance` in `vt/conformance_test.go` runs the built-in scripts and
  compares `vt/testdata/golden/conformance/*.golden` on every push. Add cases
  there before importing external corpora.
- CI runs the headless fixture subset on every push. Full suites are run
  manually before releases until an automated harness exists.

## Integration tests

- Spawn real children (`/bin/sh -c ...`) under a PTY, wait for output, assert
  the screen, then close.
- Use condition polling with short deadlines instead of fixed sleeps.
- Always run under `-race` in CI.
- Cover: child exit status, EOF, resize/SIGWINCH, huge output, binary garbage,
  terminal queries (child reads the reply).
- Renderer tests draw into an offscreen image and assert background colors and
  non-background glyph pixels without a window.

## Benchmarks

- `BenchmarkParser*` with plain text, SGR-dense, OSC-dense, UTF-8 and
  control-heavy inputs.
- `BenchmarkDrawFull` and `BenchmarkDrawDamage` for full-frame and damaged-row
  software rendering.
- Include before/after numbers in any PR that touches a hot path. Thresholds are
  not yet enforced in CI; regressions are caught in review.

## esctest2 (headless)

`tests/esctest2run` runs iTerm2's esctest2 suite against the headless core: it
starts `esctest.py` on a real PTY, the core answers its queries, and the runner
reads the suite's logfile. Each class gets a fresh session in `-per-class` mode
to prevent a timeout in one class from desynchronizing the protocol stream.

```sh
go run ./tests/esctest2run -include CUPTests
go run ./tests/esctest2run -per-class
make esctest2
```

Configuration used: `--expected-terminal=xterm`, `--xterm-checksum=334`,
80x25, and xterm-like default colors from the runner.

Baseline (2026-11-15): **334 passed, 44 known bugs, 189 failed, 0 unknown**.
The remaining failures are concentrated in:

- window operations (`XtermWinopsTests`, 28)
- mode reporting (`DECRQMTests`, 22)
- rectangular editing/copy/fill (`DECCRA`, `DECERA`, `DECFRA`, `DECDc`, `DECIC`, ...)
- X11 color-space specs (`CIELab`, `CIEuvY`, `TekHVC`, `rgbi`, ...)
- extended status reports and status strings (`DECDSR`, `DECRQSS`)
- DECSCA selective protection (`DECSED`, `DECSEL`)
- xterm reverse-wraparound (mode 45, `BS` tests)

The esctest2 checkout itself is third-party code under `tests/esctest2` and is
not part of the module.

## External suites

- **vttest** (xterm) is interactive and expects a human-readable terminal; run
  it manually inside `term` for release checks.
- **esctest2** (iTerm2) and **Ghostty/WezTerm VT fixtures** are candidate
  sources for headless corpora. Ghostty and WezTerm publish MIT-licensed
  `.vt`/expected-screen fixtures that map well onto the golden harness; port a
  subset into `vt/testdata` with provenance before claiming conformance.
- `libvterm` tests target its own C API and are not directly reusable.

## CI

- macOS: `gofmt` check, full `go vet`, `go test -race ./...`, `go build ./...`.
- Linux: the portable packages (`vt`, pty, session, input, render) are vetted and
  tested under `-race`; the Gio UI is built and tested only on macOS until the
  Linux GUI dependencies are wired into CI.
- Lint job (macOS) with golangci-lint v2 config.
