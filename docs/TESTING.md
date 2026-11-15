# Testing

## Test levels

| Level | What it proves | Where |
|---|---|---|
| Unit | parser tokens, screen operations, SGR/color math, OSC policy, image protocol parsing and caps | `vt/**/*_test.go` |
| Golden screen | end-to-end behavior of byte scripts | `vt/testdata/golden/` |
| Fuzz | no panics/hangs, chunk-boundary independence | `vt` fuzz targets |
| Conformance | parity with xterm/vttest expectations | `vt/testdata/golden/conformance/` |
| Integration | PTY, signals, resize, child lifecycle | `internal/session/session_test.go` |
| Renderer | pixel colors, glyph presence, viewport, cursor blink, inline-image compositing | `internal/render/render_test.go` |
| Input | key/escape and mouse encoding | `internal/input/*_test.go` |
| Config | defaults, overrides, validation, theme application | `internal/config/config_test.go` |
| UI routing | Gio focus/filter delivery of EditEvent and keys | `internal/ui/ui_test.go` |
| Benchmarks | throughput, frame time and allocation regressions | `Benchmark*` |
| Differential | agreement of `vt` with an independently written VT emulator | `tests/tuitest` (separate module) |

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

Baseline (2026-11-15): **526 passed, 41 known bugs, 0 failed, 0 unknown**.
The remaining 41 are xterm's own documented bugs (`@knownBug(terminal="xterm")`
in the suite), so any unexpected failure is a regression. Recent work closed
the DECRQM/DECRQSS/DECDSR clusters, rectangle and column editing, selective
erase, X11 color spaces, saved-cursor semantics, XTSAVE/XTRESTORE, DECSCL
conformance levels, window operations and the title stack.

The esctest2 checkout itself is third-party code under `tests/esctest2` and is
not part of the module.

## Differential testing against tuitest's emulator

`tests/tuitest` is a vendored copy of [tuitest](https://github.com/Gaurav-Gosain/tuitest)
(MIT), a headless harness for TUI programs. It carries a VT emulator
(`tuios.dev/vt`, on ultraviolet) that is independent of `vt`. The differential
tests feed the same bytes to both and compare the visible grid, cell widths,
cursor and alternate-screen state.

The checkout is its own Go module, so nothing in `make test`, `make lint` or
`go test ./...` from the root module touches it. It has its own dependency graph
and requires Go 1.26+.

```sh
make vtdiff          # curated corpus, text-and-layout comparison (~1s)
make vtdiff-random   # 1000 seeded scripts; failures are minimized
```

Two environment variables matter:

- `TERM_VTDIFF_ITER=n` — number of randomized scripts (used by `make vtdiff-random`).
- `TERM_VTDIFF_STYLE=1` — also compare colors and attributes. Off by default
  because the reference emulator applies the current colors to erased cells
  inconsistently; xterm's `ClearCells` always does, and `vt` follows xterm.

The differential test is a **discovery tool, not the regression net**. `vt`
follows xterm and esctest2; when the two emulators disagree, check xterm or DEC
STD 070, then either fix `vt` and add an ordinary unit test, or record the
divergence as a reference bug. Known reference divergences, each verified
against xterm source or esctest2:

- resetting 47/1049 in a different mode than the one used to enter does not
  leave the alternate screen;
- entering the alternate screen again (mode 47 then 1049) does not clear it,
  although xterm's 1049 calls `ClearScreen`;
- ICH/DCH and insert mode are bounded by the top/bottom margins (xterm edits
  the line regardless; `DCH_WorksOutsideTopBottomMargin`);
- IL/DL are performed outside the scroll region (xterm ignores them;
  `IL_AboveScrollRegion`, `DL_OutsideScrollRegion`) and do not move the cursor
  to the left margin as xterm's `DeleteLine`/`InsertLine` do;
- DECOM does not home the cursor to the top margin;
- SU/SD/RI scroll the whole screen instead of the margins in some positions,
  and the scroll margins are lost while the alternate screen is active;
- incomplete UTF-8 interrupted by a control byte is dropped (xterm emits
  U+FFFD);
- erase fills do not consistently carry the current colors;
- a standalone combining mark is dropped when the cell was never written;
- the pending-wrap (last-column) flag is not set while autowrap is off, and
  DECSC/DECRC do not preserve it.

The matcher is deliberately coarse: it keys off the minimized script's escape
sequences, so a genuine bug in an already-classified area would be skipped.
Keep `make esctest2` green; that suite is the finer net for margins, line
editing and alt-screen semantics.

Bugs this harness has already found and that are now covered by unit tests:
wide glyphs overwriting the first half of another wide glyph, erase cells not
carrying the current colors, standalone combining marks being dropped, a wide
glyph written past the right edge with autowrap off, and IND/RI/LF not clearing
the pending-wrap flag.

`TestVTRandomized` minimizes a failing script to a few tokens, matches it
against these classes, and only fails on a new one. Add a class to
`referenceBugs` in `term_vtdiff_test.go` only after confirming the reference is
wrong and xterm agrees with `vt`.

## Manual smoke matrix

`docs/SMOKE.md` is the interactive checklist: rendering, selection/copy, paste
safety, clipboard/notification/bell policy, keyboard protocols, search, resize
and vttest. Run it before tagging a release; the automated suites cover the
deterministic parts, but platform dialogs, clipboard permissions and window
manager behavior only show up interactively.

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
