# Roadmap

Each milestone ends with a demoable state and a test suite that covers it.
Checklist items land with their `docs/PROTOCOL.md` row and tests.

## Current priority

macOS developer polish (M5) is complete and Linux builds, runs and passes its
race suite from source. **M6 — the headless core/client architecture** is the
default path: the protocol, core workspace, pane worker processes, server,
client mirror, Gio client and headless integration tests are in the tree, with
shared sessions and graceful handoff shipped. Remaining M6 work is image replay
for late attach, TUI reconnect across a handoff and optional extras.
Linux `.deb`/`.rpm` packages ship for `term-headless` and the Gio UI (built on a
Linux host). Developer ID signing/notarization remains paused; unsigned macOS
builds are the current distribution. The remaining M4 UX items stay in the
backlog and do not block M6.

## M0 — Foundations

- [x] Repository scaffolding: module, docs, CI, lint, Makefile
- [x] Architecture, testing, security docs and ADRs
- [x] Pin tool versions (golangci-lint, gofumpt, goimports) in the Makefile and
  CI; no `@latest`
- [x] CI green on macOS and Linux, including the full Gio client build and race
  tests on Linux after installing the X11/Wayland/EGL development packages
- [x] Build version stamping: `term -version` reports tag/commit/build
  time/toolchain; `make build VERSION=...` supports reproducible overrides

## M1 — VT core (headless) — complete

- [x] DEC ANSI tokenizer state machine (CSI/OSC/DCS/APC), chunk-invariant
- [x] Screen model: cells, wide/continuation cells, grapheme clusters
- [x] C0/ESC/CSI cursor and editing commands
- [x] SGR: 16/256/truecolor, colon forms, underline styles, underline color
- [x] Modes: DECSET/DECRST, alt screen, DECSTBM, origin/insert/wrap
- [x] OSC dispatcher with policy events: title, palette, colors, cwd,
  hyperlinks, clipboard, notifications, shell integration
- [x] Terminal responses: DA1/DA2/DA3, DSR, DECRQM, DECRQSS, XTGETTCAP, XTVERSION
- [x] Scrollback ring buffer and damage tracking
- [x] Golden harness + `FuzzParser` + chunk-invariance fuzz
- [x] Machine-checked protocol contract: `TestProtocolCoverage` verifies every
  v1 ID in `docs/PROTOCOL.md` against an existing test
- [x] Bounded `FuzzOSC`, `FuzzDCS` and `FuzzAPC` targets with result caps
- [x] Headless conformance fixtures; parser benchmark ≥ 20 MB/s

Measured on an M4 (arm64) with the current benchmarks, which drain events and
damage each iteration (medians in `benchmarks/darwin-arm64.txt`): ASCII
56.6 MB/s, SGR 100 MB/s, OSC 58.9 MB/s and UTF-8 29.6 MB/s. ASCII and SGR
report zero allocations per iteration; OSC and UTF-8 report 1.44 MB/12288
allocs and 41 KB/5120 allocs respectively. These numbers are host-specific;
the recorded baseline, per-target medians and the exact command live in
`benchmarks/README.md`.

**Exit:** met. `make test`, `make conformance`, `make fuzz-short` and
`make bench` are live, and every protocol behavior has a named test.

## M2 — Minimal app — implemented

- [x] `internal/pty` with `github.com/aymanbagabas/go-pty`
- [x] `internal/session` reader loop, write-back, resize
- [x] Gio window and event loop, keyboard input, IME commit text
- [x] Font loading and monochrome glyph mask cache (Go Mono, no fallback yet)
- [x] Render: backgrounds, glyphs, attributes, cursor styles (selection stub)
- [x] Window title from OSC 0/2, child exit handling

**Exit:** `make run` opens a window running the login shell. Window lifecycle,
PTY/session, input encoding and renderer pixels are covered by tests or smoke
runs. An interactive visual check of typing, `vim` and `htop` is the remaining
manual step before M3 sign-off.

## M3 — v1 protocol completeness (in progress)

- [x] Rich configuration: fonts (family/file/index/size/line-height),
  embedded Ghostty theme catalogue by name plus imported themes,
  window/shell/env/cursor/selection settings, and `-dump-config`
- [x] Truecolor, 256-color and 16-color rendering with themes
- [x] Wide chars, emoji, combining marks, mode 2027
- [x] Underline color and full SGR 4:x styles: single, double, curly, dotted
  and dashed are drawn distinctly
- [x] Mouse reporting: X10, VT200, button-event, any-event; SGR 1006, UTF-8,
  urxvt and legacy encodings; wheel and drag
- [x] Focus events (DECSET 1004)
- [x] Bracketed paste and Cmd+V clipboard paste
- [x] Synchronized output (DECSET 2026) with a one-second safety timeout
- [x] Scrollback viewport: wheel, Shift+PageUp/PageDown, Shift+Home/End
- [x] Cursor styles (DECSCUSR) and cursor blinking
- [x] Selection and copy (Cmd+C); vi-style copy mode remains M4
- [x] Unsafe-paste warning for multiline/control-character pastes
- [x] Resize with reflow (primary screen and scrollback; alt screen stays a
  fixed cell buffer)
- [x] Kitty keyboard protocol and modifyOtherKeys encoding
- [x] OSC 52 writes with policy, desktop notifications, bell feedback
- [x] Headless esctest2 harness (`tests/esctest2run`, `make esctest2`);
  baseline 526 passed / 41 known (xterm bugs) / 0 failed
- [x] Close the esctest2 clusters: DECRQM, DECRQSS, DECDSR, DECSCA selective
  erase, reverse-wrap, rectangular/column editing, X11 color spaces,
  DECSCL conformance, XTSAVE/XTRESTORE, window operations and title stack
- [x] Selection/copy and OSC 52 policy are wired; no v1 protocol rows remain open
- [x] Scrollback search (Cmd+F / Cmd+G / Escape by default)
- [x] Configurable keybindings: action-first `[keybindings]`, multiple key
  specs per action, aliases and `"none"` unbinding
- [x] Multiple terminal windows: `new-window` opens a window with its own
  shell/PTY; `close-window` closes one; `quit` closes all
- [x] Inline images: iTerm2 OSC 1337 `File`/`MultipartFile` and kitty graphics
  direct-stream PNG/RGB/RGBA with zlib, chunks, queries and deletion
- [x] Sixel graphics (DCS `Ps;Ps;Ps;q`): 256 persistent registers with VT340
  defaults, HLS/RGB color introducers, raster attributes, repeats and
  transparent backgrounds, emitted as RGBA through the inline-image pipeline
- [x] OSC 8 hyperlink allowlist/sanitization, underline and confirmation-gated
  Command/Ctrl-click activation
- [x] vttest manual run (2026-11-15; includes screen features, DECSCNM)
- [x] Recorded benchmark suite (`benchmarks/`, `make bench-record`;
  reference baseline and budgets in `benchmarks/README.md`)

**Exit:** v1 release candidate. A single pane with modern protocol support and
no known protocol gaps in the matrix.

## M4 — Post-v1

- [x] Tabs and splits with per-pane sessions, a split tree, tab bar, pointer
  routing, focus switching and tab/pane keybindings
- [x] Draggable split ratios, directional pane focus and tab-bar overflow
- [ ] Layout profiles and named keybinding profiles
- [ ] Copy mode (vi-style)
- [x] Basic font fallback: configurable per-rune chain (Menlo, STIX Two Math,
  Apple Symbols, Hiragino on macOS; DejaVu/Noto elsewhere)
- [x] Color emoji on macOS through CoreText/CoreGraphics; `emoji-font` selects
  the family (system default or e.g. Noto Color Emoji)
- [x] Programming ligatures through OpenType shaping (`font-ligatures`)
- [ ] Full fallback shaping and Nerd Font glyph shaping; color emoji on Linux
- [x] Kitty animation (full-canvas frames plus playback control) and Unicode
  placeholders (U=1, U+10EEEE, diacritic row/column and inheritance);
  partial-frame composition remains unsupported
- [x] Pointer shapes (OSC 22) and opt-in OSC 50 font changes
- [x] Config reload from disk (`cmd+alt+r` and SIGHUP) for theme, fonts,
  ligatures, tab bar, keybindings and policy settings
- [ ] Theme auto-discovery
- [ ] Accessibility: VoiceOver, high contrast, reduced motion
- [x] Session state: seed new sessions from the last directory, and inherit
  the focused pane's shell cwd
- [x] macOS packaging: universal unsigned `.app`, `Info.plist`, icon and zip;
  optional `make sign` / `make notarize`

## M5 — macOS developer polish — complete

- [x] Padding, opacity and background images. `[window] padding` insets the
  panes, `[window] opacity` sets the macOS window alpha, and `[background]`
  paints a cover/contain/stretch/tile image behind every pane with its own
  opacity.
- [x] Per-pane font sizes: the zoom actions change only the focused pane, and
  its cell metrics, grid and PTY size follow. New tabs/splits inherit the
  focused pane's zoom; the configured `font-size` stays the shared base.
- [x] Per-style font families: `font-family-bold`, `font-family-italic` and
  `font-family-bold-italic` select installed faces; empty values try the
  primary family's matching face and otherwise synthesize bold/keep the
  primary face. Styled runs use their own faces, with fallback through the
  chain and ligature shaping kept on regular-style ASCII runs.

## M6 — Headless core and UI clients (in progress)

Target: a local-only, persistent session architecture that preserves current
behavior while moving ownership out of the UI.

Design documents:
[ARCHITECTURE.md](ARCHITECTURE.md),
[design/CORE-PROTOCOL.md](design/CORE-PROTOCOL.md),
[design/CONFIG.md](design/CONFIG.md),
[adr/0015-process-architecture.md](adr/0015-process-architecture.md).

- [x] Draft ADR 0015, target architecture, protocol and config-ownership docs;
  archive the v1 architecture reference.
- [ ] Review/accept the architecture and protocol v1; resolve open decisions
  (query baseline, observer promotion, font-osc50 ownership).
- [x] Headless foundation: private transport, TERM-IPC/1 (features, topology,
  pane/worker streams), pure core workspace, per-pane worker process, core
  server, client mirror and hidden `__core`/`__worker` roles. Headless
  core→worker→client tests receive real shell output.
- [x] First Gio client: default launch starts/attaches to the core, renders
  snapshots/damage with its own fonts, handles input, tabs/splits, resize,
  scrollback fetching, title/bell and detaches without killing sessions. The
  v1 in-process window has been removed.
- [x] Extra windows live in the same UI process (one macOS application entry),
  and `term ls` / `term attach <id>` list and select live sessions from the
  CLI. `-e` runs a private ephemeral core so a one-shot command cannot mix
  with the user's sessions.
- [x] Client selection/copy, bracketed paste, mouse reporting, local
  OSC 52/notification policy and the macOS physical-key chord monitor.
- [x] Client scrollback search with Cmd+F/Cmd+G, Escape clear, page fetching
  and highlight navigation.
- [x] Client OSC 8 link confirmation/opening, OSC 22 pointer shapes, OSC 50
  font requests and unsafe-paste confirmation.
- [x] Extra client windows: `new-window` opens another window in the same UI
  process so macOS keeps one application entry; each window starts a new
  session and is its own controller. `term ls` and `term attach <id>` choose a
  detached session from the CLI.
- [x] Client inline images: iTerm2 OSC 1337, kitty direct data, animation,
  Unicode placeholders and sixel, decoded and composited client-side.
- [x] Session picker: with several sessions, a launch shows a keyboard/mouse
  chooser (free, attached and `New session` rows) instead of attaching to the
  newest free one.
- [ ] Image replay to a client that attaches after placements were created.
- [x] Shared sessions: multiple input-capable clients per session, input vs
  resize capabilities, the smallest interactive grid, per-client view, and
  read-only observers (ADR 0021, protocol 1.4).
- [x] Graceful core handoff: worker quiesce/adopt, state handoff, listener and
  worker fd transfer, client reconnect (ADR 0020).
- [ ] TUI and control-client transparent reconnect across a handoff (the GUI
  reconnects; one-shot ctl commands fail and are retried by the caller).
- [x] `term attach --read-only` (observer mode) for a desktop window.
- [ ] `term tui --read-only`.
- [x] Client writes through a bounded asynchronous writer, so a stalled core or
  SSH link cannot freeze the UI event loop.
- [x] Session identification: per-session title and working directory from the
  active pane in the picker and `term ls`, an optional bounded screen preview
  for the selected session, and `term rename`/picker `r` for a user-chosen
  name. New `session-metadata` protocol feature; `SessionSummary` is unchanged.
- [x] Client presentation reload: `[reload] watch`, `cmd+alt+r` and SIGHUP
  rebuild fonts, theme, padding, opacity, background, tab bar, keybindings and
  policy without restarting sessions.
- [x] Core-side session config reload and `GET_SESSION_CONFIG`; scrollback
  applies live, shell/env/cwd to new panes.
- [ ] Optional `presentation-defaults` for clients with no local config.
- [x] Worker heartbeat probes and a bounded worker input writer.
- [x] Client synchronized-output batching (mode 2026): hold the last presented
  frame, buffer damage and force a full repaint on reset or the one-second
  safety timeout.
- [x] Tab-strip overflow: mouse-wheel scrolling, active-tab reveal and scrolled
  hit testing.
- [x] Core lifecycle: per-user socket, detached spawn, stale-socket recovery,
  version handshake, auto-exit when no sessions remain.
- [x] Workspace model: sessions, tabs, split tree, ratios, active pane,
  running/exited/crashed states, close vs detach semantics.
- [x] Pane workers: PTY + `vt.Screen` + scrollback, full snapshots, damage
  coalescing, input/resize, worker crash reporting.
- [x] Client mirror: renderer/selection/search sources, modes, cursor,
  explicit color/cursor overrides and the link table.
- [x] Config split: core reads session/worker settings; client reads
  presentation/policy settings; live reload on both sides; no client config on
  the wire.
- [x] Feature parity: tabs/splits, search, selection/copy, inline images,
  sixel, kitty graphics, OSC 52/8/9/777/50/22 policy, synchronized output and
  font/theme reload. Shell integration UI and image replay remain.
- [ ] Image replay for panes that already have placements when a client
  attaches.
- [ ] Failure hardening: worker crash, client crash, core crash, stale socket,
  app-update protocol mismatch, policy timeout/cancel.
- [ ] Performance and test gates: protocol golden/fuzz, detach/attach,
  two-client themes/fonts, race, throughput and memory budgets.
- [x] Cut over from in-process session ownership; the old path is removed.

**Exit:** closing the UI leaves shells and tabs running; relaunching reattaches;
the last live pane ends its session and the core exits; no remote listener and
no client presentation config reaches the core.

## M7 — Control plane, agents and remote

Post-M6 capabilities, using the core/client boundary.

- [x] Headless control client (`internal/control`): list/create/attach,
  send text and keys, capture visible and scrollback text, wait, resize and
  close. `CREATE_SESSION_EX` (`session-config`) gives a session its own
  command/cwd/environment; later tabs/splits inherit it.
- [x] `term ctl`: `ls`, `new`, `panes`, `send`, `keys`, `capture`, `wait`,
  `resize`, `close`; sessions persist after the CLI exits.
- [x] `term mcp`: stdio MCP server over the control plane with
  list/create/send/capture/wait/resize/close/observe/detach tools. Agent
  sessions are controller-owned; UI-owned sessions are observer-only.
- [ ] Local control follow-ups: split/move pane commands, `run --wait`,
  JSON output for every CLI command, controller promotion and multi-agent
  arbitration.
- [x] Visual bell: `[bell] visual` flashes the window briefly for BEL, so
  `sound = false` gives a muted terminal. Shares the bell rate limiter.
- [x] Program status (OSC 7501) phase 1: structured idle/working/done/blocked/
  error records in `vt`, worker events, tab/window/picker markers and
  `term ls`/MCP aggregates. Optional attention effects remain phase 2. See
  [adr/0018-program-status-and-attention.md](adr/0018-program-status-and-attention.md)
  and [reference/osc-7501-program-status.md](reference/osc-7501-program-status.md).
- [ ] Agent status adapters on top of program status (attention inbox,
  optional notifications).
- [ ] Controller/observer clients, session picker and detach/attach UX.
- [x] In-window attach: `term attach` run in a pane replaces that window's
  session, with a return stack and `--destroy` (ADR 0023).
- [x] Remote attach over SSH stdio: `term attach --ssh host [id]`, remote
  `term ls --ssh`, a same-user `__remote-proxy`, and local UI rendering of the
  remote session. No listener and no forwarding; SSH does auth/encryption.
- [x] Direct file transfer over the attach target: `term cp --ssh`, MCP
  upload/download on a separate connection with per-chunk acks (ADR 0022).
- [ ] UI drag-and-drop file transfer and a transfer progress panel (needs
  Gio file-drop events; `term cp` and MCP already cover the operation).
  TXF/1 (ADR 0014) remains for sessions that end inside tmux/screen.
- [x] `term-headless`: a CGO-disabled, statically linked pure-Go companion
  with `__core`/`__worker`/`__remote-proxy` and `ls`/`ctl`/`mcp`. It installs
  on a Linux server without Go or X11/Wayland/desktop libraries, and is the
  default `--remote-term` client target.
- [ ] Remote follow-ups: non-interactive SSH UX polish/ControlMaster reuse,
  bounded async transport writer and compression/coalescing for slow links,
  observer/takeover when a remote UI already controls the session, remote
  ctl/MCP over the same tunnel, and the TUI attach fallback (ADR 0017).
- [ ] Optional scripting/automation layer on top of the control protocol;
  TOML remains the config format.

## Paused

These are deliberate decisions, not forgotten work.

- **Developer ID signing and notarization** — paused; unsigned macOS builds are
  used internally and distributed manually.
- **Linux desktop effects** — paused. Linux builds and runs from source and
  now ships `.deb`/`.rpm` packages for `term-headless` and the Gio UI (see
  `docs/LINUX.md`); there is no AppImage, tray integration, autostart entry or
  desktop notifications/dialogs/open-URL/color-emoji yet.

## Performance budgets

| Metric | Target |
|---|---|
| Cold start | < 100 ms |
| Input latency p99 | < 10 ms |
| Frame rate | 120 Hz capable, idle = no redraw |
| Parser | ≥ 20 MB/s |
| RSS with 10k scrollback | < 200 MB |
