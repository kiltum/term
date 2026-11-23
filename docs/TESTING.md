# Testing

## Test levels

| Level | What it proves | Where |
|---|---|---|
| Unit | parser tokens, screen operations, reset policy, reflow, SGR/color math, OSC policy, image protocol parsing and caps | `vt/**/*_test.go` |
| Golden screen | end-to-end behavior of byte scripts | `vt/testdata/golden/` |
| Protocol contract | every v1 ID maps to an existing test | `vt/protocol_coverage_test.go` |
| Fuzz | no panics/hangs, chunk-boundary independence, bounded replies/events | `vt`, `internal/protocol`, `internal/themes`, `internal/search`, `internal/config` fuzz targets |
| Conformance | parity with xterm/vttest expectations | `vt/testdata/golden/conformance/` |
| Integration | PTY, signals, resize, child lifecycle, kitty client round-trip | `internal/session/session_test.go`, `internal/session/kitty_test.go` |
| Renderer | pixel colors, glyph presence, viewport, cursor blink and the unfocused hollow cursor, inline-image compositing and cache eviction/pruning, virtual-image fallback, OpenType ligature shaping | `internal/render/render_test.go`, `internal/render/ligature_test.go` |
| Input | key/escape and mouse encoding | `internal/input/*_test.go` |
| Image viewer | GIF composition, fitting, placeholder output and core round-trip | `cmd/term/icat_test.go` |
| Config | defaults, overrides, validation, theme application, `config.example.toml` dump parity | `internal/config/config_test.go`, `internal/config/example_test.go` |
| Client | Gio focus/filter delivery of EditEvent and keys; topology application; split layout and directional focus; key routing and bindings; mirror damage; scrollback history requests; paste policy; scrollback search; link lookup | `internal/clientui/clientui_test.go` |
| Control | create/send/capture/observer against a real core with a fake worker; missing-core listing; key encoding; capture trimming/truncation | `internal/control/control_test.go` |
| MCP | SDK handshake, tool catalogue/schemas, no-core list/create errors | `internal/mcp/mcp_test.go` |
| Remote | SSH command quoting, marker scanning past shell noise, generic stream handshake | `internal/remote/remote_test.go`, `internal/client/conn_test.go` |
| Headless | core command helpers (shell/env/cwd/locale), shared ctl/list/mcp CLI, static no-cgo build | `internal/corecmd/*_test.go`, `internal/termcli/*_test.go`, `make linux` |
| Inline images | placement decoding, delete/delete-all, document-row mapping, virtual sources, renderer compositing | `internal/clientui/image_test.go`, `internal/render/render_test.go` |
| Protocol images | image event round-trip, payload validation and size caps | `internal/protocol/messages_test.go`, `internal/protocol/worker_test.go` |
| Runtime state | atomic save/load, private permissions, malformed state, XDG path, cwd inheritance | `internal/state/state_test.go`, `internal/platform/cwd_test.go` |
| Benchmarks | throughput, frame time and allocation regressions | `Benchmark*` |
| Differential | agreement of `vt` with an independently written VT emulator | `tests/tuitest` (separate module) |

### Named regression coverage

- Reset policy: `TestFreshScreenUsesDefaultModes`, `TestRISRestoresDefaultModes`,
  `TestDECSTRRestoresDefaultModesAndKeepsMouse`, `TestRISResetsTransientState`
  and `TestDECSTRResetsTransientStateButKeepsDocument` in
  `vt/reset_test.go`.
- Explicit session overrides: `TestColorOverridesTrackApplicationOnly`,
  `TestColorOverridesSurviveSoftReset` and `TestCursorOverrides` in
  `vt/overrides_test.go`; worker frame extraction and scrollback in
  `internal/worker/pane_test.go`.
- Reflow streaming and reset drift: `TestReflowHugeLogicalLine` and
  `TestResetClearsNELReverseWrapSuppression` in `vt/reflow_test.go`.
- REP fast path and cluster semantics: `TestRepeatLastMatchesExplicitWrites`
  and `TestRepeatLastFallsBackForClustersAndWideCells` in `vt/repeat_test.go`.
- Single mode table: `TestModeTableStructure`, `TestModeTableSetReportReset`,
  `TestModeTableSaveRestore`, `TestModeTableUnknownModes` and
  `TestModeTableCoversProtocolDoc` in `vt/modes_table_test.go`.
- Kitty resource accounting: `TestKittyFrameCap`, `TestKittyImageStoreCap`,
  `TestStoredImageCostAccountsOverhead`, `TestKittyVirtualPlacementBoundsDisplay`,
  `TestKittyRejectedTransmitDropsNumber` and
  `TestKittyDroppedEventNotAcknowledged` in `vt/image_test.go`.
- Renderer image cache, alpha and virtual fallback:
  `TestRendererImageCacheOversizedEntry`, `TestRendererPrunesScaledImages`,
  `TestRendererVirtualImageCacheReused`,
  `TestRendererTransparentImageNoAlphaAccumulation`,
  `TestRendererOversizedVirtualCell` and
  `TestRendererViewportDamageRowsWhileScrolled` in
  `internal/render/render_test.go`.
- Ligature run-mask overhang: `TestLigatureMaskIncludesFinalOverhang` in
  `internal/render/ligature_mask_test.go`.
- Client model: `TestKeyFiltersRouteInput`, `TestApplyTopologyPreservesPanes`,
  `TestLayoutSplitsByRatioWithGap`, `TestDirectionalFocus`,
  `TestMirrorDamageAccumulation`, `TestHandleMessagesApplyToPaneMirrors`,
  `TestScrollPaneClampsAndRequestsHistory`, `TestPasteTextBracketsAndCaps`,
  `TestSearchReceivesHistoryAndFindsMatch`, `TestLinkAtDocument` and
  `TestChooseSession`, `TestSyncFrameBatching`,
  `TestTabScrollAndHitTest`, `TestApplyPresentationReload` and
  `TestUserInputReturnsToLiveView` in `internal/clientui/clientui_test.go`;
  `TestShellJoinQuotesEveryToken`, `TestWaitPreambleSkipsShellNoise` and
  `TestWaitPreambleReportsEarlyEOF` in `internal/remote/remote_test.go`;
  `TestNewStreamHandshake` in `internal/client/conn_test.go`; image handling in
  `TestImagePlacementAndDocumentMapping`, `TestVirtualImage` and
  `TestImageClearOnDeleteAll` in `internal/clientui/image_test.go`;
  `TestParseSessionID` and `TestWriteSessionTable` in
  `internal/termcli/sessions_test.go`.
- Program status (OSC 7501): `TestProgramStatusReportAndQuery`,
  `TestProgramStatusReplacesRecordAndIgnoresBadPairs`,
  `TestProgramStatusRecordsClearAndInheritance`,
  `TestProgramStatusLimitsAndValidation`, `TestProgramStatusLifetimes`,
  `TestProgramStatusProcessExitDropsActive`, `TestProgramStatusRecordCap` and
  `FuzzProgramStatus` in `vt`; `TestProgramStatusProcessExitSendsClearedState` in
  `internal/worker`; `TestProgramStatusEventAndAggregate` in
  `internal/server`; `TestPickerProgramStateLabels` and
  `TestProgramRecordsDriveTabMarker` in `internal/clientui`; `TestProgramStatusGolden`
  in `vt`; protocol round-trips for full-state and aggregate messages.
- Authorization and display safety: `TestCrossSessionCommandsAreRejected`,
  `TestUnattachedClientCannotReadHistory`, `TestShutdownRequiresController`,
  `TestPolicyReplyRequiresTargetClient` and `TestCreateSessionNameSanitized`
  in `internal/server`; `TestDisplayCWDSanitizesAfterUnescape`;
  `TestWaitPreambleEnforcesByteLimit` in `internal/remote`;
  `TestPickerCancelledRenameKeepsName` and `TestApplyProgramStateUsesSequence`
  in `internal/clientui`.
- Session metadata: `TestPaneCWDAndSessionMeta` in `internal/core`;
  `TestTakePreviewSamplesBottomRows` in `internal/worker`;
  `TestSessionMetadataTitleCWDAndPreview`, `TestSessionMetaRequiresFeature`
  and `TestRenameSessionBroadcast` in `internal/server`;
  `TestPickerLabelsUseNameAndTitle` and `TestPickerPreviewRendersSampledGrid`
  in `internal/clientui`; `TestWriteSessionTable`,
  `TestSessionJSONIncludesMetadata` and `TestTableTextTruncates` in
  `internal/termcli`; protocol round-trips for the metadata, rename and worker
  preview messages.
- Control and MCP: `TestCreateSendCaptureAndObserve`,
  `TestListWhenNoCore`, `TestToolsAreListed`,
  `TestListSessionsWithoutCoreIsEmpty` and `TestCreateWithoutCoreReportsError`
  in `internal/control` and `internal/mcp`.
- Reload resolution: `TestBuildPresentationAppliesOverrides` and
  `TestBuildPresentationRejectsInvalidFile` in `cmd/term/reload_test.go`.
- CLI help: `TestMainUsageCoversCommands` and `TestCommandUsage` in
  `cmd/term/usage_test.go`.
- Config and state: `TestBuildOptionsRejectsBadKeybinding`,
  `TestApplyCLIFontSizeValidates`, `TestLastWorkingDirectory` in `cmd/term`.
- macOS modified chords: `TestPlatformCtrlChordUsesPhysicalKey` proves Ctrl+D
  is encoded from the physical base key;
  `TestPlatformCommandOnlyChordRespectsBindings` covers bound vs.
  AppKit-owned Command chords.
- Config example drift: `TestExampleConfigMatchesDefaults` in
  `internal/config/example_test.go`.
- Session kitty polling: `TestKittyIcatIntegration` in
  `internal/session/kitty_test.go` polls for the placement instead of sleeping
  a fixed amount after the child exits.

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
- Every v1 row in `docs/PROTOCOL.md` is registered against a test in
  `vt/protocol_coverage_test.go`; the coverage test enforces the mapping.
- Goldens live in `vt/testdata/golden/`; their provenance is recorded in
  `vt/testdata/golden/conformance/PROVENANCE.md`.

## Protocol contract coverage

`TestProtocolCoverage` parses `docs/PROTOCOL.md` and checks it against
`protocolTestRegistry` in `vt/protocol_coverage_test.go`:

- every `v1` ID must have a registry entry, and every named test must exist in
  the `vt`, `internal/input` or `internal/clientui` package;
- grouped tests are allowed, so several IDs can share one test and tests do not
  need a `TestProtocol_<ID>` name;
- registry entries for `v2`, `out` or unknown IDs fail, as do rows with
  conflicting statuses.

Add a new row to `docs/PROTOCOL.md` and a registry entry in the same change.
`make test` fails if either half is missing.

## Fuzzing

Targets:

- `FuzzParser` — arbitrary bytes must never panic, corrupt dimensions, or grow
  memory without bound.
- **Chunk invariance** — writing the same input in 1-byte, random-sized and
  whole-buffer chunks must produce identical screen state and responses.
- `FuzzOSC` — payload dispatch respects length caps and the security policy;
  replies, events, clipboard/text payloads and scrollback stay bounded.
- `FuzzDCS` — DECRQSS/XTGETTCAP dispatch never echoes untrusted input to the
  screen and bounds its replies.
- `FuzzAPC` — kitty graphics dispatch respects the image byte/pixel/placement
  caps and returns bounded replies and events.
- `FuzzSixel` — sixel DCS decoding respects the byte/pixel/dimension caps and
  the per-sequence work budget, and every emitted placement has valid
  dimensions and RGBA length.
- `FuzzProgramStatus` (`vt`) — OSC 7501 reports and queries never panic, stay
  within the record caps, and apply the documented lifetimes.
- `FuzzDecodeMessage`, `FuzzDecodeClientMessage` and `FuzzDecodeWorkerMessage`
  (`internal/protocol`) — client/worker message decoders reject truncated,
  oversized or impossible-count payloads without panicking or allocating past
  the remaining bytes.
- `FuzzSniffContent` (`internal/themes`) — every kitty/TOML/YAML/plist parser,
  including binary-plist shared references and truncated input, must not panic
  or allocate without bound.
- `FuzzParseContent` (`internal/themes`) — each theme-content parser (kitty,
  Ghostty TOML, YAML and XML/iTerm2 plist) returns an error rather than
  panicking on malformed or truncated input.
- `FuzzParseBplist` (`internal/themes`) — binary property lists, including
  NSColor archives and shared references, must not panic or allocate without
  bound.
- `FuzzFind` (`internal/search`) — arbitrary documents and queries respect the
  match, logical-row and document-row caps, and every match stays in the
  document.
- `FuzzDecode` (`internal/config`) — strict TOML decoding, keybinding merge and
  validation never panic or accept an out-of-range value. Theme file loading is
  excluded so fuzz input cannot make the process read arbitrary paths.

Each target uses a fresh screen or synthetic document and caps its input; the
shared `fuzzCheckScreen` assertions make a resource-bound bug a deterministic
failure instead of an OOM.

Run locally:

```sh
go test ./vt/... -run '^$' -fuzz FuzzParser -fuzztime 30s   # make fuzz-short
make fuzz-all FUZZTIME=30s                                  # every target, bounded
go test ./vt/... -run '^$' -fuzz FuzzParser -fuzztime 10m   # nightly
```

`go test -fuzz` accepts one target per invocation, so CI runs the scheduled fuzz
job as a matrix over `FuzzParser`, `FuzzOSC`, `FuzzDCS`, `FuzzAPC`,
`FuzzSixel`, `FuzzProgramStatus`, `FuzzDecodeMessage`,
`FuzzDecodeClientMessage`, `FuzzDecodeWorkerMessage`, `FuzzSniffContent`,
`FuzzParseContent`, `FuzzParseBplist`, `FuzzFind` and `FuzzDecode`. Each target
registers its seeds inline with `f.Add`; there is no `testdata/fuzz` corpus. A
crash is a bug: commit the minimized input as an inline seed together with the
fix.

## Conformance

- **vttest** (Thomas Dickey): run it manually inside `term` for release
  checks; record the pages exercised in `docs/SMOKE.md`.
- **esctest2** (Thomas Dickey's suite, formerly iTerm2's esctest): run
  headlessly with `make esctest2`; failures are triaged into golden fixtures
  where possible.
- **Ported fixtures:** WezTerm, Ghostty and xterm test corpora may be adapted
  for the headless core. Record the source, commit and license in
  `vt/testdata/golden/conformance/PROVENANCE.md` before committing fixtures.
- `TestConformance` in `vt/conformance_test.go` runs the built-in scripts and
  compares `vt/testdata/golden/conformance/*.golden` on every push. Add cases
  there before importing external corpora.
- CI runs the headless fixture subset on every push; esctest2 and the tuitest
  differential corpus run on the weekly/manual lane. vttest remains manual.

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
  control-heavy inputs. Each iteration drains events and damage so a long run
  measures the parser rather than accumulated UI state.
- `BenchmarkReflow` for a full paragraph rewrapping in both directions,
  `BenchmarkImageProtocol` for the core image sequence path,
  `BenchmarkImageCompositing` for renderer scaling/compositing,
  `BenchmarkSearchScrollback` for `internal/search` over a mixed document, and
  `BenchmarkInputEncode` (legacy, modifyOtherKeys, kitty and bracketed paste)
  for `internal/input`.
- `BenchmarkDrawFull` and `BenchmarkDrawDamage` for full-frame and damaged-row
  software rendering.
- `BenchmarkParserControlHeavy` is a screen-clear/cursor-churn stress case, not
  a throughput budget: its MB/s is intentionally low.
- Include before/after numbers in any PR that touches a hot path. Thresholds are
  not yet enforced in CI; regressions are caught in review.

Recorded baselines live in `benchmarks/<goos>-<goarch>.txt` and are produced by
`make bench-record` (six runs per benchmark, plus a header with host, Go version
and the exact command). `make bench-compare BENCH_NEW=<file>` uses the pinned
`benchstat` from `make tools` to show the statistical diff. See
`benchmarks/README.md` for the reference table and release budgets.

## esctest2 (headless)

`tests/esctest2run` runs esctest2 against the headless core: it starts
`esctest.py` on a real PTY, the core answers its queries, and the runner reads
the suite's logfile. Each class gets a fresh session in `-per-class` mode to
prevent a timeout in one class from desynchronizing the protocol stream.

The checkout is a git submodule pinned in `.gitmodules` to
<https://github.com/ThomasDickey/esctest2> commit
`2798f12149a19c3295e9b4853ab2da4b2eff1b2b` (2026-09-13, GPL-2.0). A fresh clone
acquires it reproducibly:

```sh
git submodule update --init tests/esctest2
go run ./tests/esctest2run -include CUPTests
go run ./tests/esctest2run -per-class
make esctest2
```

See `tests/PROVENANCE.md` for the upstream attribution and local additions.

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
and follows its `go.mod` (Go 1.27.3 at the vendored commit), which is newer than
the oldest Go version named in its upstream README. Use the toolchain selected
by `tests/tuitest/go.mod` when running it. See `tests/PROVENANCE.md` for the
upstream commit and local additions.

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
- **esctest2** (Thomas Dickey) and **Ghostty/WezTerm VT fixtures** are candidate
  sources for headless corpora. Ghostty and WezTerm publish MIT-licensed
  `.vt`/expected-screen fixtures that map well onto the golden harness; port a
  subset into `vt/testdata` with provenance before claiming conformance.
- `libvterm` tests target its own C API and are not directly reusable.

## M6 implementation foundations (in tree)

The design is moving into code. These packages exist now and are covered
independently; they are not wired into `cmd/term` yet.

- `internal/transport` — private runtime dir, Unix socket, stale cleanup,
  same-UID peer credentials and the single-core lock.
- `internal/protocol` — TERM-IPC/1 framing/handshake/feature negotiation,
  topology and baseline messages; snapshot/worker codecs are a later layer.
- `internal/core` — pure workspace topology/liveness/attach model.
- `internal/client` — pane mirror implementing renderer/selection/search
  sources, snapshot application, plus the core connection handshake.
- `internal/worker` — headless PTY + vt.Screen pane, full/damage frames,
  history pages and events, plus worker/core wire conversion.
- `internal/server` — local core listener, workspace dispatch, worker
  supervision and process spawn.
- `internal/workerproc` — hidden worker-process loop and frame/event pump.
- `internal/clientui` — first Gio client: core attach, topology/layout,
  snapshots/damage, input, tab strip, scrollback fetching and detach semantics.
- `cmd/term __core` / `__worker` — hidden local roles used by the new
  architecture; the default window path is still v1.
- `vt` now tracks application-set palette/default colors, cursor style and
  blink separately from client defaults (`TestColorOverrides*`,
  `TestCursorOverrides`).

## M6 core/client architecture tests (planned)

Before the rewrite cutover, the design in [ARCHITECTURE.md](ARCHITECTURE.md) and
[design/CORE-PROTOCOL.md](design/CORE-PROTOCOL.md) requires:

- **Core state machine:** create/split/close/exit/crash, detach/attach, stale
  socket, controller promotion, last-pane and auto-exit rules.
- **Protocol:** golden frames for full/damage/state/event messages; fuzz
  truncation, split chunk boundaries, oversized lengths, invalid UTF-8,
  unknown types and version mismatch; identical decode regardless of frame
  chunking.
- **Worker integration:** real PTY, resize/SIGWINCH, huge output, binary
  garbage, child exit, worker crash, no-client parsing without damage backlog,
  image/link replay on reattach.
- **Client mirror:** damaged-row application, cursor/modes, explicit palette
  and cursor overrides, selection/search over history rows, resize.
- **Two-client:** controller/observer, different fonts and themes on one
  session, query baseline, resize authority, promotion policy.
- **Security:** socket permissions and peer checks, no network listener,
  policy timeout/deny with no controller, control commands impossible from
  terminal output.
- **Performance:** attach latency, input latency, output MB/s, process count,
  memory per pane, coalescing under a slow client, detach/attach churn.
- **Parity:** tabs/splits, search, selection/copy, images, sixel, kitty,
  clipboard/notification/URL policy, shell integration, synchronized output and
  config reload.

These are gates for M6; they are not part of the current v1 suite yet.

## Linux

The full module is built, vetted and race-tested on Ubuntu in CI. Manual
headless checks use Xvfb and package builds use nfpm (`docs/LINUX.md`); the
remaining Linux desktop effects are follow-ups.

## CI

`.github/workflows/ci.yml` runs these jobs:

- **format** — installs the pinned `gofumpt` and `goimports` versions and runs
  `make fmt-check`, which walks module package directories only and never the
  vendored `tests/tuitest` module or `tests/esctest2` submodule.
- **tidy** — `go mod tidy -diff`, so `go.mod`/`go.sum` drift fails the build.
- **test** — macOS and Linux both run `go vet ./...`, `go test -race ./...`
  and `go build ./...`. The Linux job installs the X11/Wayland/EGL development
  packages first so the Gio client and `cmd/term` build and test there too.
  A CGO-disabled `go build ./cmd/term-headless` check keeps the server
  companion free of desktop dependencies.
- **conformance** — `make conformance` on every push.
- **lint** — golangci-lint v2 with the version pinned in the workflow (never
  `@latest`).
- **fuzz** (weekly and manual) — a matrix over `FuzzParser`, `FuzzOSC`,
  `FuzzDCS`, `FuzzAPC`, `FuzzSixel`, `FuzzProgramStatus`,
  `FuzzDecodeMessage`, `FuzzDecodeClientMessage`, `FuzzDecodeWorkerMessage`,
  `FuzzSniffContent`, `FuzzParseContent`, `FuzzParseBplist`, `FuzzFind` and
  `FuzzDecode`, 60 seconds each.
- **esctest2** and **vtdiff** (weekly and manual) — both sources are
  reproducible: esctest2 through the pinned submodule and tuitest through the
  vendored module. They are advisory lanes rather than per-PR gates.
