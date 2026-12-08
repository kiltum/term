# term

A GPU-accelerated terminal emulator written in Go for macOS and Linux.
macOS is the packaged distribution; Linux builds and runs from source (see
`docs/LINUX.md`).

**v1 target:** a single-pane terminal with complete modern protocol support —
truecolor and 256/16 colors, wide chars and emoji, styled underlines, all
practical OSC codes, mouse reporting, bracketed paste, synchronized output and
scrollback. The v1 release is a single pane; tabs, splits and scrollback search
landed as post-v1 work, while vi-style copy mode and the remaining ROADMAP M4
items are future.

## M6 architecture (implemented core/client path)

The default launch uses the M6 core/worker/Gio-client path; the v1 in-process
window has been removed. The accepted target is a headless per-user core, one
worker process per pane and UI clients that render a session with their own
fonts, theme and policy. There are two client shapes: the Gio GUI and the ANSI
text client (`term tui` / `term-headless tui`), which shares the core protocol,
`internal/client` mirror and `internal/input` encoding but renders the active
pane to the current terminal. With several sessions it shows a text picker;
with a shared-session core a session already controlled by another client
accepts an input-only attachment so the TUI can type without changing the
geometry; an older core falls back to read-only observation. The TUI
intentionally has no images, mouse, selection or scrollback browsing. **Read the design before touching session/UI ownership:**

- `docs/ARCHITECTURE.md` — target architecture and current client parity
- `docs/design/CORE-PROTOCOL.md` — TERM-IPC/1 wire contract
- `docs/design/CONFIG.md` — session config vs client config vs session state
- `docs/adr/0015-process-architecture.md` — decision record
- `docs/adr/0016-agent-control-and-mcp.md` — headless control/MCP
- `docs/adr/0017-remote-attach-over-ssh.md` — SSH remote attach
- `docs/adr/0023-in-window-attach.md` — in-window attach and `--destroy`

Do not implement target-only package layouts or protocol messages as if they
already exist. M6 changes are gated by the roadmap and parity tests. The
design's core invariants: core never reads or accepts client presentation
config; workers never read config files; application-set colors/cursor are
session state with explicit "set" markers; clients own fonts/opacity/padding/
background/keybindings/policy and render session content themselves.

## Commands

| Command | Purpose |
|---|---|
| `make tools` | install the pinned golangci-lint, gofumpt, goimports, benchstat, nfpm (once per machine; `make build` does not need them) |
| `make build` | build `bin/term`, the macOS OpenGL fallback `bin/term-gl`, and the pure-Go `bin/term-headless` |
| `make linux` | cross-build static `bin/linux-<arch>/term-headless` for amd64 and arm64 (`LINUX_ARCHS=arm64` for one) |
| `make linux-ui` | build the Gio UI for Linux on a Linux host (cgo + X11/Wayland/EGL dev packages) |
| `make linux-packages` | build `.deb`/`.rpm` in `dist/linux` with nfpm; `UI=0` for headless only, `make deb`/`make rpm` for one format |
| `make run` | run from source |
| `make test` | unit + golden tests |
| `make test-race` | suite under the race detector |
| `make bench` | parser/renderer benchmarks |
| `make bench-record` | record `benchmarks/<goos>-<goarch>.txt` |
| `make bench-compare BENCH_NEW=<file>` | benchstat diff against the baseline |
| `term -version` | print release, commit, build time and toolchain |
| `kill -USR1 <pid>` | diagnostic builds only: write all goroutine stacks to `$TMPDIR/term-stack-<pid>.txt` (GUI, core and workers; see `docs/DEBUGGING.md`) |
| `scripts/term-hang-report.sh` | one-command hang report: finds term processes, writes stacks/sample/system info and prints one archive |
| `make package` | build universal unsigned `dist/term.app` and zip (clean user build) |
| `make dist` | build the macOS zip plus Linux `.deb`/`.rpm` packages for this version into `dist/` (Linux UI package only on a Linux host) |
| `make local` | build the diagnostic variant in `dist-local/` (`DIAG=1`, `-version` ends with `diag`, SIGUSR1 stack dumps) and install it at `/Applications/term.app` |
| `make package DIAG=1` | diagnostic bundle for a tester who must capture a hang |
| `make icons` | regenerate the app-icon assets (needs ImageMagick) |
| `make sign` / `make notarize` | optional Developer ID signing / notarization |
| `make lint` | golangci-lint (v2 config) |
| `make fmt` / `make fmt-check` | gofumpt + goimports check |
| `make fuzz-short` | 30s parser fuzz run |
| `make fuzz-all` | bounded run of every fuzz target |
| `make conformance` | protocol conformance fixtures |
| `make esctest2` | headless esctest2 suite, one fresh session per class |
| `make vtdiff` | curated differential tests against tuitest's emulator |
| `make vtdiff-random` | seeded randomized differential sweep |
| `term -dump-config` | print the effective config with comments; the header names the config file and shows a safe write-back command |
| `term -list-themes` | print the embedded theme catalogue |
| `term -list-fonts [-cyrillic\|...] [-script name] [-chars text] [-v\|-json]` | list monospaced families whose regular face fully covers the requested script/glyphs |
| `term -theme <name\|file>` | use a theme for this run only (same names as the catalogue; reloads keep it) |
| `term help [cmd]` | top-level CLI help; unknown commands print usage and exit 2 |
| `term ctl <cmd>` | headless control CLI: `ls`, `new`, `panes`, `send`, `keys`, `capture`, `wait`, `resize`, `close` |
| `term mcp` | stdio MCP server for local agents (sessions, input, capture, wait, screenshot, upload/download) |
| `term mcp help` | print the agent-oriented MCP operating guide (also `term-headless mcp help`) |
| `term attach --ssh host [id]` | attach the local client to a remote core over SSH stdio |
| `term ls --ssh host` | list a remote core's sessions over SSH |
| `term ls` | list live sessions (id, tabs, panes, attached/free) |
| `term attach [id]` | attach a UI window to a live session; no id picks the newest free one |
| `term cp [--ssh host] SRC :DST` | copy one file to/from a session host; `:` is the session cwd |
| `term icat <image>...` | display images/GIFs inline through the kitty graphics protocol |
| `term tui [id]` | attach in the current terminal with a text UI (no GPU; servers, serial paths, low-memory hosts) |
| `term input-source [--watch]` | print the active macOS keyboard layout id and name (keys for `[cursor.layout-colors]`) |
| `term install-cli` / `term uninstall-cli` | symlink `term` and `term-headless` into PATH (`/usr/local/bin` if writable, else `~/.local/bin`); also in the app menu as "Install Command Line Tool…". Never automatic |
| `go test ./vt/... -update` | regenerate golden screens — review the diff |

## Layout

```
cmd/term/             GUI entrypoint: flags, session bootstrap, app.Main
cmd/term-headless/    pure-Go server: core/worker/proxy/ls/ctl/mcp, no Gio
vt/                   PUBLIC, pure terminal core: parser, screen, modes, OSC
internal/pty/         PTY spawn, resize, child lifecycle
internal/session/     PTY + vt.Screen + response write-back
internal/render/      software frame renderer, glyph mask cache, damage repaint
internal/input/       keyboard and mouse encoding
internal/presentation/ client presentation settings (fonts, theme, policy)
internal/clientui/    Gio client: windows, event loop, key mapping, rendering
internal/tui/         ANSI text-mode client: renderer, key parser, termios
internal/core/        pure workspace topology/liveness and attach model
internal/corecmd/     shared __core role (session command/env/cwd config)
internal/termcli/     shared ls/ctl/mcp CLI, also used by term-headless
internal/server/      headless per-user core: listener, workers, forwarding
internal/worker/      one pane: PTY + vt.Screen, snapshots, damage, history
internal/workerproc/  hidden worker-process loop
internal/client/      core connection and client-side pane mirror
internal/clientipc/   same-user GUI socket for in-window attach requests
internal/control/     headless control client: list/create/input/capture/wait
internal/mcp/         stdio MCP adapter over internal/control
internal/protocol/    TERM-IPC/1 framing, negotiation and message codecs
internal/transport/   runtime socket, lock and peer credentials
internal/launch/      find or start the per-user core
internal/remote/      SSH stdio transport and remote proxy marker
internal/config/      TOML config, themes, validation
internal/cwd/         OSC 7 working-directory normalization (shared core/client)
internal/proccwd/     child shell cwd lookup (libproc/procfs; OSC 7 fallback)
internal/state/       persisted last working directory
docs/                 architecture, protocol matrix, testing, security, ADRs
vt/testdata/          conformance fixtures and golden screens
tests/esctest2/       third-party esctest2 checkout (not part of the module)
tests/tuitest/        third-party TUI harness + VT emulator (separate module)
```

Run flags: `-e <command>`, `-config <path>`, `-font-size <sp>`, `-theme <name|file>`;
`TERM_DEBUG=1` enables event-loop debug logging.

## Invariants (do not break)

1. **`vt/` is pure.** No UI, no OS APIs, no `time`, no goroutines, no file or
   network I/O. One goroutine calls into it at a time; it returns state and
   response bytes. This is what makes conformance testing and reuse possible.
2. **Every sequence is documented and tested.** Add a row to
   `docs/PROTOCOL.md` and a golden test in the same change. Never mark a
   sequence supported without a test that names it.
3. **cgo is quarantined.** It comes from `internal/clientui` via Gio, from
   `internal/platform` macOS glue (AppKit selector and reopen hooks), and from
   `internal/proccwd`'s libproc cwd lookup (a no-cgo fallback exists).
   `vt`, `internal/session`, `internal/input` and `internal/render` stay pure Go.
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
  a cell stores a cluster, not a rune, when mode 2027 is enabled. Mode 2027 is
  **on by default**. Applications can reset it for xterm-style wcwidth behavior:
  regional indicators become one column each and zero-width marks attach
  without consuming a cell so line editors stay aligned. Cursors over wide
  cells span both columns.
- Mode metadata lives in one `modeTable` (`vt/csi_modes.go`): set side effects,
  DECRQM state, XTSAVE support and reset behavior. Add a row there when adding
  a mode; `TestModeTableCoversProtocolDoc` checks it against `docs/PROTOCOL.md`.
  Hot behavioral modes stay in the typed `Modes` struct.
- Synchronized output (DECSET 2026) means "do not present until reset": buffer
  damage, do not drop it.
- macOS press-and-hold accents are disabled per app in
  `platform.DisablePressAndHold` (called before `app.Main`): a held character
  key must repeat into the pane, not open the accented-variants picker. Do not
  remove it; the setting is the app's own preference, not the global one.
- macOS: plain and Option-composed characters arrive through `key.EditEvent`;
  do not re-send printable `key.Event`s. Alt+special keys still carry ModAlt.
- macOS printable modified chords use the physical key, not the layout
  character. Control chords (`ctrl+d`, `ctrl+[`, `ctrl+shift+...`) and
  Command/Command+Option chords are intercepted by an `NSEvent` monitor scoped
  to Gio views and fed through the normal key path, so a Cyrillic or other
  non-Latin input source does not change Ctrl+D or `cmd+alt+r`/`cmd+alt+w`.
  Command chords are claimed only when `[keybindings]` owns them; unbound ones
  return to AppKit for Hide/Minimize/Spotlight. Add bindings normally.
- OSC 7501 program-status records live in `vt` per pane (bounded, LRU): parsing,
  `clear` subtrees, `app` inheritance, the detection reply and lifetime rules
  (RIS clears, DECSTR keeps, OSC 133 `A`/process exit drop working/blocked).
  Workers send the full record set when it changes; the core caches it,
  assigns a per-pane sequence and sends full-state `PANE_PROGRAM` messages only
  to clients that negotiated the feature. Per-report events are not used. BEL stays a
  one-shot attention request; status changes never trigger bells or
  notifications (ADR 0018).
- Graceful core handoff (ADR 0020): a new binary's `__takeover` sends
  `HANDOFF_REQUEST`, the old core quiesces workers and passes the listener and
  worker fds with `SCM_RIGHTS`, and the new core adopts them before `HANDOFF_ACK`.
  The old core must never return early, kill workers or unlink the socket after
  a successful handoff (`SetUnlinkOnClose(false)` + `finishHandoff`); a failed
  attempt resumes workers. The worker protocol is now a compatibility contract:
  old core ↔ new worker and new core ↔ old worker both happen after an update.
  Clients reconnect on `HANDOFF`; worker code stays until the pane exits.
- Direct file transfer (ADR 0022) runs on its own `AttachTransfer` connection,
  scoped to the session cwd, one file, per-chunk acks, size+hash verify and
  atomic rename. It is never triggerable by terminal output. The transfer-only
  mode receives no snapshots and does not count as a pane viewer.
- Session config reload is core-owned: `watchSessionConfig` updates new-pane
  defaults and live scrollback (`WORKER_SET_SCROLLBACK`), while explicit
  `CREATE_SESSION_EX` configs are kept. `GET_SESSION_CONFIG` returns the
  resolved config.
- In-window attach (ADR 0023): `TERM_SESSION_ID`, `TERM_PANE_ID` and
  `TERM_CORE_SOCKET` are exported into every pane's environment; each GUI
  process listens on a 0600 `c<pid>.sock` beside the core socket with a
  peer-UID check. `term attach` inside a pane asks local clients for the window
  whose active pane is the source; that window dials the target first, then
  swaps sessions and pushes the previous one on a stack. `cmd+alt+w` pops the
  stack (second press closes); a session that ends pops automatically.
  `--destroy` needs an explicit id and deletes over the attach connection
  (drained before close); a new-window `--destroy` applies to that window's
  first attachment only.
  `[window] attach-in-place = false` makes the GUI answer new-window, so the
  CLI falls back to its normal separate-window path. The endpoint is not
  reachable from terminal output.
- `SessionSummary` and the 1.0 message layouts are frozen. Session titles,
  working directories, previews and renames travel in the optional
  `session-metadata` feature (`LIST_SESSION_META`, `SESSION_META_LIST`,
  `RENAME_SESSION`, `SESSION_RENAMED`, worker preview requests). The core only
  caches what workers report; it never parses terminal output, and previews are
  bounded cell samples that clients render themselves.
- The client reloads presentation config live: `[reload] watch` (default),
  `cmd+alt+r` and SIGHUP rebuild fonts, theme, padding, opacity, background,
  tab bar, keybindings and policy without restarting sessions. The core does
  not yet push session/worker settings (scrollback, shell/env for new panes).
- Remote attach uses the user's ssh
  (`ssh -T host term-headless __remote-proxy`); the proxy only copies
  bytes to the remote core socket after the `TERM-REMOTE/1` marker. ssh may
  prompt for a password, one-time code or host-key confirmation when the
  process has a controlling terminal (prompts go to /dev/tty, so the protocol
  stream stays clean); without one, `-o BatchMode=yes` is added and auth
  failure reports that no terminal is available. `-J jump` works on
  `term ls`/`attach`/`rename`, with other flags via `--ssh-arg`. Never add a
  network listener or weaken known_hosts. Each window opens its own ssh until
  multiplexing lands.
- Attachments carry separate input and resize capabilities (ADR 0021,
  feature `shared-session`): `PANE_INPUT` requires input, topology and
  `SET_PANE_SIZE` require resize. Several clients may type; the session grid is
  the smallest grid requested by any resize-capable client. The active tab and
  pane are per-client view (`clientState.sharedSession`); the core keeps only a
  preview hint. Old clients keep modes 0/1 and the one-controller behavior.
  `CREATE_SESSION_EX` (`session-config`) is optional and must stay
  feature-negotiated. Captured terminal text is untrusted data and is never
  executed. `DELETE_SESSION`
  (`session-delete`, ADR 0019) is the single deliberate exception: the picker
  may force-remove any session, killing its workers and detaching attached
  clients. Keep it feature-gated, confirmed (`d` then `y`), and never reachable
  from terminal output.
- Gio routes `key.EditEvent` and focused key events only to a tag registered
  with `event.Op`, `key.InputHintOp` and `key.FocusCmd`. Register the
  `key.FocusFilter` during the same frame (`gtx.Event`) or `Router.Frame`
  clears focus. The client does this in every frame; see
  `internal/clientui/clientui_test.go`.
- Gio's `Window.Option` and `Window.Perform` block until the event loop runs the
  queued task. Never call them from `FrameEvent` or a key handler; schedule with
  `go w.Perform(...)` / `go w.Option(...)`. Never return from the window event
  loop before its `DestroyEvent` either: a live NSWindow without a receiving
  loop makes `gio_onDestroy` block in `FlushEvents` (observed as a beachball).
  Close only through `clientState.requestClose`: it sets `closing`, waits for
  the frame handshake to finish, then retries `Perform(ActionClose)`. The loop
  stops drawing once closing is set and keeps draining until `DestroyEvent`;
  the manager drops the window on `ClosingEvent` so a Gio window that never
  destroys cannot keep the process alive. Never return from the loop before
  `DestroyEvent`.
- Renderer pixels and `FrameEvent.Size` are device pixels. Size the grid from
  `gtx.Constraints.Max` (inset-adjusted), not raw logical units.
- Apply themes and scrollback in `session.Config.Init`, before the reader starts.
  Do not race the parser with post-`Start` screen mutation.
- Synchronized output (mode 2026) is enforced by the client: while it is set
  the last presented pane image is kept and damage is buffered, with a
  one-second safety timeout; resetting the mode forces a full repaint. The
  core only tracks the mode.
- Image resources are budgeted, not just size-checked: kitty stored images
  charge payload + 64 B per image/frame with 64-image/1024-frame caps; `U=1`
  spans clamp to the pixel caps; oversized virtual canvases draw per cell;
  animation roots and frames for unplaced images are pruned; translucent
  images composite only on repainted rows.
- `Cmd+Q` closes every window in the process; `cmd+alt+w` closes one window
  and only detaches its client. A window that cannot start fails the UI
  process, while a later window's failure is logged.
- RIS and DECSTR share `defaultModes` and `resetCommon`. DECSTR keeps the
  document, cursor and mouse mode; RIS resets the document. Both clear NEL's
  `suppressRevWrap`.
- Clipboard paste is asynchronous: `gtx.Execute(clipboard.ReadCmd{...})`, then
  handle `transfer.DataEvent` in the next `gtx.Event` drain.
- Resize is three operations that must stay consistent: `vt.Screen.Resize`,
  `pty.Resize`, and the renderer's cell metrics.
- XTWINOPS run against a virtual display (1920x1080) inside `vt`; call
  `Screen.SetCellSize` before pixel reports are meaningful. Window resize ops
  change the grid, and the UI should adopt the new size on its next frame.
- X11 color specs (`rgbi:`, CIEXYZ, CIEuvY, CIExyY, CIELab, CIELuv, TekHVC)
  follow Xlib's Xcms math exactly, including gamut compression; do not
  "simplify" the tables or floating-point order.
- Runtime state is not config: the last working directory lives in
  `$XDG_STATE_HOME/term/state.json` (or `~/.local/state/term/state.json`).
  Window placement and initial size are left to the OS and `[window]` config,
  not persisted state. New tabs/splits inherit the focused pane's process cwd;
  writes are atomic and private. Never put machine state in the config file or
  dotfile-synced paths.
- Window padding is a layout inset, not part of the renderer. The optional
  `[background]` image is scaled once per content size and painted behind all
  panes; with it active the UI sets `render.View.TransparentBackground` so
  default-background cells show the image. Explicit cell backgrounds,
  selection/search tints, inline images, glyphs and the cursor stay opaque.
  Window opacity is an AppKit property applied through `platform.SetWindowOpacity`
  after the first frame and after reload, never from inside a frame.
- macOS without a Metal device (most GPU-less VMs) runs `bin/term-gl`, built
  with `-tags nometal` (Gio's OpenGL backend) and shipped next to `term` in the
  bundle. `term` probes `MTLCreateSystemDefaultDevice` at startup and
  `syscall.Exec`s the sibling when Metal is missing; `-opengl` forces it, and a
  late `metal:` failure from the window loop tries the same fallback once.
  `TERM_GL_ACTIVE=1` guards against exec loops. Never solve this by changing
  Gio's backend at runtime: the choice is a build tag in `gioui.org/app`.
- Broadcast input (`cmd+shift+i`, action `broadcast-input`) is client-local and
  per window: `sendInput` sends the focused pane's encoded keyboard/paste bytes
  to every other live pane in every tab of that clientState via `sendToPane`.
  It never crosses the core, other windows or other clients; mouse, focus
  notifications and paste confirmations stay on the focused pane. The window
  title gets a `[broadcast]` suffix while active. `cmd+d` remains split-right;
  do not move this into the core.
- Per-layout cursor colors (`[cursor.layout-colors]`, macOS): the GUI reads the
  active input source through `platform.CurrentInputSource` (TIS) and swaps
  each pane's `BaseCursor` on layout changes, so application OSC 12 colors
  still win (the swap uses `Mirror.SetBaseColors`, which preserves overrides).
  Keys are input-source ids like `com.apple.keylayout.US` or
  `com.apple.keylayout.RussianWin`; users discover them with
  `term input-source --watch`. Other platforms have no layout API and ignore
  the table. The TUI does not use it. **TIS queries assert off the AppKit main
  thread in an app process (SIGTRAP in cgo)**: the C side returns "no source"
  off-main, `QueryInputSource` delivers through
  `dispatch_async(dispatch_get_main_queue())` (never `Window.Run`, which
  queues into a frame loop that may be idle and deadlock), and the
  `input-source` CLI locks its main goroutine and runs `CFRunLoopRun` in watch
  mode. Deliveries are queued to one dispatcher goroutine (latest id wins);
  **never** call the handler on the AppKit main thread: `Window.Invalidate`
  there takes Gio's `invMu` and then `FlushEvents`/`nextEvent` re-locks it,
  deadlocking the UI (a caught hang showed exactly that stack).
- The macOS application menu is built once by Gio in `gio_main` (Hide, Quit);
  the "Install Command Line Tool…" item is inserted from the first window's
  `w.Run` main-thread hop (`platform.InstallCLIMenu`), never from `FrameEvent`.
  `install-cli` links `term` and `term-headless` — both must ship in the
  bundle's `Contents/MacOS`; it refuses to clobber foreign links or files, and
  never escalates privileges (an unwritable `/usr/local/bin` falls back to
  `~/.local/bin`).
- `cmd+i` opens the per-window theme overlay (`ActionThemeMenu`). It previews
  by updating only `st.opts` theme fields, `st.colors`, selection color, tab
  bar and the query baseline; fonts/padding are untouched. Confirm keeps
  `st.themeName` across `applyPresentation` reloads; Esc restores the captured
  options. The choice is per window and never written to config. See
  `internal/clientui/thememenu.go`.
- Font zoom is per pane (`paneState.fontZoom`); the configured `font-size` is
  the shared base. The zoom actions and `Cmd+0` change only the focused pane,
  new tabs/splits inherit its delta, and a config reload keeps each pane's
  delta. Do not reintroduce a window-wide zoom field.
- Per-style faces live in `render.Options.BoldFont`/`ItalicFont`/`BoldItalicFont`
  and are resolved by `fonts.ResolveStyle`. A real style face suppresses the
  synthetic bold second pass; a missing style glyph falls back to the regular
  face with synthesized bold. Styled cells stay out of shaped ligature runs so
  the run mask cannot silently use the regular face.
- Config is strict TOML and lives at `$XDG_CONFIG_HOME/term/config.toml` or
  `~/.config/term/config.toml` (the legacy Application Support path is a
  read-only fallback). A first launch with no flags and no existing config
  (including the legacy path) writes `config.Dump(config.Default())` there
  atomically (dir 0700, file 0600); creation failures are logged, not fatal.
  Every new option needs a default, validation, a commented line in
  `config.Dump`, and a dump→parse round-trip test. Relative theme/font paths
  resolve against the config file's directory.
- Custom fonts are cell-grid rendered: document that monospaced fonts are
  expected. `internal/fonts.Resolve` owns family lookup; the renderer only
  consumes parsed bytes.

## Docs

- docs/ARCHITECTURE.md — M6 target architecture
- docs/design/README.md — M6 design index and review checklist
- docs/design/CORE-PROTOCOL.md — core/client and core/worker protocol
- docs/design/CONFIG.md — config/state ownership
- docs/PROTOCOL.md — supported-sequence matrix (source of truth)
- docs/TESTING.md — golden/fuzz/conformance workflow
- docs/SECURITY.md — OSC 52/8, images, paste policy
- docs/reference/osc-7501-program-status.md — OSC 7501 program status spec
- docs/LINUX.md — Linux build dependencies, headless/Xvfb checks and gaps
- docs/ROADMAP.md — milestones
- docs/RELEASING.md — versioning, tagging and packaging
- docs/SMOKE.md — interactive pre-release checklist
- docs/DEBUGGING.md — SIGUSR1 stack dump and native hang diagnostics
- docs/adr/ — recorded decisions
