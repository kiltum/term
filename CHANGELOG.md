# Changelog

All notable changes are recorded here. The project follows
[Semantic Versioning](https://semver.org/): `MAJOR.MINOR.PATCH`, with release
candidates tagged `-rc.N`.

## [1.1.19] - 2026-12-21

### Fixed

- Ligature runs are now scaled horizontally to the terminal cell grid. Fonts
  whose hinted cell width rounds differently from HarfBuzz's unhinted advance
  (such as Fira Code) no longer drift and overlap glyphs in long lines.

## [1.1.18] - 2026-12-18

### Changed

- Core updates now trigger on build identity as well as protocol minor, so
  patch releases hand off the running core instead of leaving old cores and
  workers behind. Handoff v1 remains compatible with older cores; missing
  worker PIDs from pre-1.1.14 cores are accepted.
- The v1.1.0 worker message set is documented as the frozen baseline. New
  workers advertise/accept feature negotiation and validate the worker
  protocol major.

### Fixed

- Worker channel descriptors no longer leak into shell children or their
  descendants.
- New workers arm a liveness watchdog after the first core heartbeat and exit
  if the core goes silent, preventing orphan workers from spinning after a
  lost core.
- `term-hang-report.sh` now records sample failures instead of aborting,
  waits for late Go stack dumps, collects per-thread snapshots, verifies the
  destination directory, and falls back across archive formats and locations.

## [1.1.17] - 2026-12-18

### Fixed

- Cursor movement (`BS`, `CUB`, `CUF`) now crosses soft-wrapped row boundaries
  in full-screen autowrap mode. After unterminated output leaves the prompt
  mid-line, recalling and editing a wrapped command keeps the cursor on the
  logical input line instead of stopping at the left border or moving over
  empty cells.

## [1.1.16] - 2026-12-16

### Fixed

- With `quit-on-last-close = false`, clicking the Dock icon after the core
  exited with its last session now restarts the core and opens a window.
- Dock reopen now uses the normal launch attach flow: it attaches a free
  detached session, shows the session picker when appropriate, or creates a
  new session instead of always creating one.

## [1.1.15] - 2026-12-16

### Fixed

- macOS window close no longer deadlocks the AppKit main thread when the
  window is closing while Gio is delivering events. The close action is now
  dispatched on the AppKit main queue, preventing Gio from reinitializing a
  destroyed window while its destroy event is still pending.
- The core no longer leaks a client write-loop goroutine for every closed
  control/UI connection.

### Docs

- Added Arch Linux build dependencies to `docs/LINUX.md`.

## [1.1.14] - 2026-12-15

### Added

- Configurable broadcast-mode frame: `[broadcast] color` (default bright red)
  and `width` in dp (default 2; 0 hides it) draw a border around the window
  while broadcast input is active so the mode is visible when switching
  windows.
- `term tui` applies the same `[paste] warn` and `[paste] max-bytes` policy as
  the graphical client and reports send errors instead of silently truncating
  a paste stream.

### Changed

- README, feature comparison, security/testing docs and the LLM contribution
  policy were refreshed; `term ctl` help now lists every supported flag.

### Fixed

- Config reload: a config file created after startup or the higher-precedence
  legacy/new XDG path is now noticed, edits made in the first second are not
  lost, reloads wake idle windows, sequential reloads cannot apply stale
  options, `quit-on-last-close` changes take effect live, and `-theme` is
  passed to a freshly launched or taken-over core. Relative auto-discovered
  theme files are stored as absolute paths.
- Find bar and keyboard: macOS command-chord releases no longer close the bar
  or step twice, Command shortcuts work while the picker or theme preview is
  open, Ctrl-bound search shortcuts work on macOS, paste state no longer
  leaks into later terminal pastes, timed-out history searches fall back to
  cached history and the live screen, and search results are cancelled cleanly
  on edits, detached panes, evictions and continuous output.
- Client lifecycle: failed attaches and switches cannot leak connections after
  window close, a window finishing its dial cannot appear after Cmd+Q, the
  picker height accounts for its title gap and error row, and the session
  picker/theme preview respect `attach-in-place` and reload state.
- Images: regular and virtual placements share one 32-placement and 64 Mi-pixel
  decoded budget with retained animation roots, and compressed image headers
  are measured before decoding.
- Paste and input: paste chunks include bracketed-paste markers within the
  frame cap; session writes are all-or-nothing and the worker applies
  backpressure instead of silently dropping chunks under a slow child. Unsafe
  bidi control U+061C is zero-width and stripped from TUI cell output.
- Security and links: OSC 8 confirmation dialogs show full URIs up to the
  protocol cap, control clients honor context cancellation (including
  cleaning up a cancelled Create), and `term ctl keys` handles shifted symbols
  and kitty report-all-keys mode.
- Core/server: graceful handoff no longer lets the old core touch adopted
  workers, waits for exit cleanup, aborts on legacy blobs without worker PIDs,
  and removes the adopted socket on close; file transfers do not block
  shutdown/handoff; session config reload preserves resolved directories;
  relative transfers use the shell's kernel cwd before the configured dir;
  transfer-only clients receive no pane/topology broadcasts; takeover fails
  closed if it cannot reacquire the runtime lock.

## [1.1.13] - 2026-12-13

### Added

- `cmd+f` opens an in-window find bar instead of a native text prompt. It has
  a text field, previous/next buttons, a current/total match counter, a close
  button, an `Aa` case toggle and a `Screen`/`History` scope toggle. Up/Down,
  Enter/Shift+Enter and `cmd+g`/`cmd+shift+g` also move between matches; Esc
  or clicking outside closes it and clears the highlight.
- Search scope is limited to the active pane. `Screen` searches the live
  screen; `History` searches the live screen plus all retained scrollback.

### Changed

- `[search] case` now only sets the find bar's initial case mode and defaults
  to `insensitive`. The legacy `smart` value is accepted and starts
  insensitive; the bar toggles case at runtime.

### Fixed

- Search no longer omits the visible screen when scrollback exists.
- Searching starts at the first match near the current viewport instead of
  jumping to the oldest scrollback match on every keystroke.

## [1.1.12] - 2026-12-08

### Fixed

- `cmd+n` no longer stops opening windows after the client has switched to a
  remote session. Remote views open a new window immediately instead of
  waiting for session metadata, and a local live-CWD lookup now falls back
  after a short deadline instead of leaving the action pending forever.

## [1.1.11] - 2026-12-08

### Added

- Broadcast input: `cmd+shift+i` toggles sending keyboard and paste input to
  every pane and tab in the current window, for driving two matching systems
  with one keyboard. The title shows `[broadcast]`; mouse, focus notifications,
  other windows and other clients are unaffected. `cmd+d` remains split-right;
  the action is configurable as `broadcast-input`.
- `[window] attach-in-place = false` makes `term attach` (local or `--ssh`)
  run inside a pane open a new window instead of replacing the current one.
  The default remains `true`.

## [1.1.10] - 2026-12-05

### Fixed

- Remote attach no longer fails when the remote `term-headless` lives in
  `~/.local/bin` (the usual `term install-cli` fallback) but the
  non-interactive ssh `PATH` omits it. A bare remote name is resolved through
  the common per-user and system install directories; `--remote-term PATH`
  still forces a custom executable.

### Added

- `term mcp help` (and `term-headless mcp help`) prints a detailed operating
  guide for LLM/automation agents: safety rules, the recommended
  create/send/wait/capture workflow, every MCP tool with its arguments, and a
  client configuration example.

## [1.1.9] - 2026-12-01

### Added

- Dragging a selection above or below a pane auto-scrolls the viewport while
  the button is held, extending the selection continuously. The scroll speed
  grows with the distance from the edge, and the top and bottom rows act as
  drop zones so the window edge does not stop the drag.

### Fixed

- Shrinking the window no longer truncates and permanently loses an unwrapped
  line whose content is wider than the new grid. Such a line wraps like a
  soft-wrapped run, and widening the window joins it back together.
- Wrapping a hard line now uses its visible glyphs only. Colored or otherwise
  styled trailing padding no longer becomes an extra blank row under every
  line when the window narrows.

## [1.1.8] - 2026-11-30

### Fixed

- Copying a selection across a soft-wrapped line no longer trims spaces at the
  wrap boundary, so text such as `12 34  56 78` pastes with the spaces that
  were displayed instead of joining into `12 3456 78`. Trailing blanks are
  still removed at hard line ends and at the end of the selection.

## [1.1.7] - 2026-11-26

### Added

- `[tabbar] delimiter-size` (dp; default 1) and `[tabbar.colors] delimiter`
  draw a configurable vertical border on both edges of every tab, so inactive
  tabs are visually separated. An empty color derives a subtle contrast from
  the tab foreground and background; size 0 hides the borders.

### Changed

- A plain `term` launch no longer opens the session picker when every live
  session is already attached; it creates a new session. The picker still
  appears when at least one session is free, and an explicit `term attach`
  with no id still opens it; `term attach <id>` joins one directly.

### Fixed

- A viewport scrolled back while output continues no longer blanks rows.
  Plain scrollback growth no longer forces a full repaint of rows that had not
  been fetched as history, newly scrolled-off live rows are kept in the
  client's cache, and cached pages shift with evictions instead of being
  dropped.
- New output in a scrolled-back viewport no longer leaves unpainted gaps that
  remained until the viewport was moved again.

## [1.1.6] - 2026-11-25

### Added

- `term attach` (local or `--ssh`) run inside a term pane now replaces that
  window's session instead of opening a second window and taskbar entry. The
  previous session stays in the core; `cmd+alt+w` returns to it. This uses a
  same-user client control socket and the new `TERM_SESSION_ID`, `TERM_PANE_ID` and `TERM_CORE_SOCKET` pane environment variables.
- `term attach --destroy <id>` removes the attached session when that view is
  closed or replaced. Nothing is destroyed without the flag.

## [1.1.5] - 2026-11-24

### Added

- `[tabbar] width = "fit" | "fill"` controls tab header width. `fill` gives
  every tab an equal share of the strip (two tabs take 50%, three 33%), while
  the default `fit` keeps the height-derived cap. `max-width` caps one tab in
  dp, so a full-screen window does not produce very wide headers.

## [1.1.4] - 2026-11-24

### Fixed

- The cell under the cursor is excluded from ligature shaping, so a block
  cursor no longer sits under part of a multi-cell ligature (for example Fira
  Code's `...` or `<=`) at the wrong size. The rest of the row keeps its
  ligatures; the break moves with the cursor.

## [1.1.3] - 2026-11-24

### Fixed

- Startup font lookup is indexed once per process instead of rescanning and
  parsing the installed font tree for every family and style. With a custom
  font and fallback chain, window appearance dropped from about 1.7 s of font
  work (and 3–4 s end to end on a cold app launch) to a few hundred ms.
- A tab or split created by a shared-session client now becomes that client's
  active view. The per-client view previously kept the old tab even though the
  creator asked for the new one.
- Starting `term` while the previous core is shutting down no longer fails
  with `launch: core did not become ready`. A core closes its listener before
  releasing the runtime lock, so the new core now waits briefly for that lock;
  the timeout error also includes the core log's last line.

## [1.1.2] - 2026-11-23

### Fixed

- New windows ask the core for the focused pane's live working directory
  instead of trusting the last rendered frame, so a silent `cd` no longer makes
  the next window start in the old directory. This also covers remote cores.
- A window whose close never produces a Gio `ClosingEvent`/`DestroyEvent` is
  dropped after a short grace period, so the process cannot survive with no
  usable window.

## [1.1.1] - 2026-11-23

### Added

- `cmd+1` … `cmd+9` select the corresponding tab; `cmd+0` remains font reset.
- New windows, tabs and splits inherit the focused pane's shell directory from
  the child process (libproc on macOS, `/proc` on Linux), with OSC 7 as the
  fallback. Hostname-qualified `file://<host>/...` reports now normalize too.
- Font selection: `term -list-fonts [-cyrillic|-hebrew|-greek|-arabic|-devanagari|-thai]`
  lists installed monospaced families whose regular face covers the requested
  script completely, with `-script`, `-chars`, `-v` and `-json` for details.
  No filter lists every monospaced family.

### Fixed

- A clipboard or policy decision that races a reconnect no longer calls a nil
  connection and crashes the UI, and the window manager counts a window that is
  still being created so the process cannot exit before it registers.
- Core handoff pauses command handling for its critical window, rolls back
  paused workers when adoption aborts, and bounds adoption so a failed takeover
  resumes the old core instead of leaving a frozen pane.
- `term ctl` and MCP resize/close now wait for the core's reply and report a
  failure instead of silently succeeding; a graceful close drains queued
  messages, and downloads reject data past the advertised size.
- File transfer only accepts an OSC 7 path (or an absolute session root) as its
  root, refuses to follow symlinks out of the session directory, and no longer
  subscribes transfer-only attachments to pane damage.
- Linux packaging: `UI=0` never emits a UI package even when a stale Linux
  binary exists, and a pre-release or dirty version uses `~` in the release
  segment so it sorts below the final package.
- TUI: changed rows are erased before drawing, a split escape sequence spanning
  reads no longer leaks text, Ctrl combinations without bytes do not fall back
  to typed text, and AltGr-composed characters send only the composed text.

## [1.1.0] - 2026-11-23

### Added

- Shared sessions (`shared-session`): a session can have several input-capable
  clients, so a GUI, a TUI and an agent can type into the same shell
  (`screen -x` style) instead of one taking the keyboard. Input and resize are
  separate capabilities; the session grid follows the smallest interactive
  client, and the active tab/pane is per client. Observers stay read-only.
  Protocol minor 1.4; old clients keep the one-controller behavior. See
  ADR 0021. `term attach --read-only <id>` keeps a desktop window as an
  observer.
- The client connection writes through a bounded writer goroutine: a stalled
  core or SSH link no longer blocks the UI event loop; a peer that stops
  draining is dropped with a clear error.

- Graceful core updates: the new binary takes over a running core through
  worker quiesce/adopt, state transfer and descriptor handoff; sessions, PTYs
  and their children survive, clients reconnect and reattach, and a failed
  takeover resumes the old core. Running workers keep their old code until
  their pane exits. See ADR 0020. The first update across the pre-handoff
  boundary (v1.0.7 and older cores) still needs its sessions to end once; every
  later update is seamless.
- Direct file transfer: `term cp [--ssh host] SRC :DST` moves one file to or
  from a session's working directory over the attach target; MCP gains
  `term_upload`/`term_download`. Chunks are acknowledged, size and SHA-256
  verified, and the destination is renamed atomically. See ADR 0022.
- Core-side session config reload: shell/env/cwd apply to new panes and
  scrollback changes reach live workers; `GET_SESSION_CONFIG` returns the
  resolved config. Per-session `CREATE_SESSION_EX` overrides are preserved.
- Worker liveness probes and a bounded worker input writer: a full PTY no
  longer blocks resize, snapshot or shutdown handling, and a wedged worker is
  logged instead of looking forever busy.
- Linux packages: `make linux-packages` (or `make deb` / `make rpm`) builds
  `.deb` and `.rpm` artifacts with the pinned `nfpm`. `term-headless` is a
  static, dependency-free package; `term` installs the Gio UI, desktop entry
  and hicolor icons and depends on the X11/Wayland/EGL runtime libraries. The
  UI package is built on Linux (`make linux-ui`); headless packages build from
  any host with `UI=0`. `make dist` puts the macOS zip and the Linux packages
  for the current version in `dist/`.

### Security

- Session-scoped authorization for every client command: a controller of one
  session can no longer type into, resize, split, close or read the history of
  another session. `SHUTDOWN` requires a controller; `POLICY_REPLY` must come
  from the client that received the request; pending policy/history request
  maps have timeouts and are purged on disconnect/worker exit.
- Untrusted display text is sanitized end to end: session names at creation and
  rename, OSC 7 CWDs after percent-decoding (so `%1b`, `%0a` and `%ff` cannot
  inject controls, invalid UTF-8 or bidi text into `term ls`/picker/MCP), and
  CLI table/JSON output. `term ctl capture`/`wait` sanitize terminal controls
  by default (`--raw` opts out).
- Remote SSH hardening: bounded and timed preamble scanning (a silent ssh is
  killed at the deadline), a handshake timeout, a stalled-write timeout and
  sanitized ssh stderr before it is printed locally.
- OSC 7501 uses full-state `WORKER_PROGRAM`/`PANE_PROGRAM` messages with a
  per-pane sequence instead of one event per report, so a report flood cannot
  detach the UI or lose a clear; attach replay is a single bounded message and
  cannot resurrect a cleared record.

### Fixed

- Plain (non-bold, non-italic) text now uses the per-rune fallback chain. A
  primary family without Cyrillic or CJK glyphs (for example macOS Courier)
  used to draw its .notdef box for every such rune; the fallback font is used
  instead, as it already was for bold and italic text.

- Window close no longer strands Gio. Every close goes through one closer that
  waits until the event loop is waiting in `Event`, because calling
  `Perform(ActionClose)` between `Event` and `Frame` deadlocks Gio's macOS
  backend. On `ClosingEvent` the loop stops drawing but keeps receiving until
  the `DestroyEvent`, and the window is dropped from the manager immediately,
  so a closed window cannot keep the process alive. A renderer failure now
  closes the window instead of returning from the loop and orphaning it.
- Holding a character key now auto-repeats into the terminal instead of opening
  macOS's accented-variants picker. The app disables
  `ApplePressAndHoldEnabled` in its own preferences before the input context
  starts, leaving the user's global defaults alone.
- Config errors now name the file, line and column and show the offending line
  with a caret, for example `term: config ~/.config/term/config.toml: line 3,
  column 2: expected '=' after key`. Unknown fields list their key and position
  too.
- macOS layout changes no longer deadlock the UI. Input-source notifications are
  queued to one dispatcher goroutine (latest id wins) instead of calling
  `Window.Invalidate` on the AppKit main thread, where Gio's `Invalidate`
  takes `invMu` and `FlushEvents`/`nextEvent` re-locks it.
- macOS builds set `MACOSX_DEPLOYMENT_TARGET` from `MACOS_MIN` (13.0). A bundle
  built on Tahoe used to carry `minos 26.0` in its cgo binaries and refused to
  start on Sonoma; the GUI binaries now advertise the same minimum as
  `LSMinimumSystemVersion`. The target is also passed through
  `CGO_CFLAGS`/`CGO_LDFLAGS`, so cgo objects cached from an earlier build are
  recompiled instead of being linked at a newer minimum (ld warned that object
  files were "built for newer macOS").
- Build setup for newcomers: `make fmt-check`, `make lint` and `make fmt` stop
  with a `run 'make tools' once` hint when the pinned tools are missing
  instead of a shell "No such file or directory". README and
  `docs/LINUX.md` document the one-time `make tools` step and note that
  `make build` needs only Go and the C toolchain.
- TUI detach no longer deadlocks: Ctrl+Q, SIGTERM and SIGHUP close the core
  connection before waiting for the reader goroutine, and the terminal (cursor
  shape, title, alt screen, bracketed paste) is restored.
- TUI input is copied out of the read buffer before the next read, so a paste
  larger than one read no longer corrupts bytes. An open bracketed paste is
  held across flush ticks instead of being dropped, and control-bearing bytes
  after an embedded `ESC[201~` go through the paste confirmation instead of
  becoming live key events.
- TUI rendering: reverse video works with the terminal's default colours
  (SGR 7), a wide glyph clipped at the last drawn column cannot wrap the line,
  modified F1–F4 and `CSI 27;mods;code~` are decoded, the grid is clamped to
  the protocol limits, and `term tui -h` prints the full help.
- The session picker scrolls around the selection, truncates by display width
  instead of rune count, and responds to SIGTERM/SIGHUP while open.
- A layout switch or config reload keeps application-set colours (OSC
  4/10/11/12): the client swaps only the base theme instead of replacing the
  mirror's overrides. `term input-source --watch` now delivers updates (the
  CLI runs the main run loop) and layout ids apply in order.
- The `term -dump-config` write-back hint no longer needs the config file to
  exist: the default path is read without `-config`, the directory is created,
  paths are single-quoted, and control characters cannot inject settings into
  the header. Dialog alerts keep their line breaks.
- Release tooling: `make sign` signs the universal `term-gl` and
  `term-headless` helpers so `codesign --verify --deep --strict` passes;
  `make notarize` rebuilds the distribution zip after stapling; `make local`
  creates a missing `INSTALL_DIR`; packaging honours `OUT_DIR` and `GO`.
- Picker rename cancellation no longer blanks the selected session name.
- The picker snapshots presentation options before starting attach/rename
  goroutines, removing a reload race.
- Program status caches skip re-sanitizing unchanged title/CWD frames, store
  cloned record ids/apps instead of substrings of the report, and ignore an
  explicit empty record id as the OSC 7501 grammar requires.
- The session picker's preview collection now polls all sessions against one
  deadline, so one slow worker cannot discard previews already received for
  the others.
- Added the OSC 7501 golden fixture (`conformance/program-status`) and
  `tests/osc7501.sh` provenance; the ADR's stray `EOF` line is removed and the
  window-title marker is documented as allowed.

### Added

- MCP/control screenshot: `term_screenshot` renders a pane's visible screen to
  PNG using the headless software renderer and the embedded font. It reads the
  client-side mirror (cells, colors, cursor), so it needs no display server and
  no macOS screen-recording permission; attached sessions are read-only.
- `cmd+i` opens a live theme preview at the right of the window. ↑/↓ (or j/k)
  applies each embedded theme immediately to that window only; Enter keeps it
  (and survives a config reload), Esc restores the previous theme. It is the
  `theme-menu` keybinding action and complements `-theme` for comparing colors
  instead of names.
- Session picker: `d` force-deletes the selected session after a `y`/`N`
  confirmation, even when another window controls it. A wedged program no
  longer forces a manual `ps ax` + kill + reattach dance. New
  `session-delete` feature and `DELETE_SESSION` message (protocol minor 1.3);
  the core kills the pane processes, detaches attached windows and acks the
  picker.
- `term -theme <name-or-file>` runs one copy of term with a theme override
  without editing the config. It accepts every `-list-themes` name, a theme
  found in the theme directories, or a theme file, and a live config reload
  keeps the override (config color overrides still apply on top).
- Hang diagnostics: diagnostic builds (`make local`, or `make package DIAG=1`)
  register `SIGUSR1` and write all goroutine stacks with version and args to
  `$TMPDIR/term-stack-<pid>.txt` without exiting; `-version` names them `diag`.
  `make package` stays the clean user build. The bundle ships
  `Contents/Resources/term-hang-report.sh`, which finds every term process,
  collects stacks, a native `sample`, process state and macOS reports, and
  prints one archive to send; `docs/DEBUGGING.md` covers it and the manual
  fallback.
- Program status (OSC 7501): programs can report `idle`, `working`, `done`,
  `blocked` and `error` records with kind, progress, app, title, message and
  record paths. `vt` validates and bounds the reports, applies the
  specification's lifetimes (RIS clears, DECSTR keeps, prompt/process exit drop
  working/blocked) and answers feature detection. Workers send full record
  state; the tab bar (multi-tab), window title, session picker, `term ls`/
  `--json` and MCP listings show the most urgent state and message. New
  `program-status` feature (`LIST_SESSION_PROGRAM`/`SESSION_PROGRAM_LIST` and
  full-state `WORKER_PROGRAM`/`PANE_PROGRAM` messages) in protocol minor 1.2.
  No automatic notifications or bells from status changes; BEL's sound/visual
  policy is independent. See ADR 0018 and
  `docs/reference/osc-7501-program-status.md`.
- Visual bell: `[bell] visual = true` flashes the window briefly for BEL and
  shares the audible bell's rate limiter. With `[bell] sound = false` and
  `visual = true` the terminal is muted but still signals a bell; both false
  silences it.
- Docs: a local reference for the Rex Program Status Protocol (OSC 7501) and
  ADR 0018 covering its adoption, attention rules (BEL is one-shot state,
  program status is persistent state) and the visual-bell decision.
- Session identification: the picker and `term ls` now show each session's
  active-pane terminal title and working directory instead of only counts.
  Selecting a session in the picker also renders a small bounded preview of its
  visible screen with the client's own fonts and theme. `term rename <id>
  <name>` (and `r` in the picker) gives a session a stable display name, and
  `term ls --json` exposes the same fields. The data travels in the new
  `session-metadata` feature (`LIST_SESSION_META`/`SESSION_META_LIST`,
  `RENAME_SESSION`/`SESSION_RENAMED`, `WORKER_PREVIEW_REQUEST`/`WORKER_PREVIEW`);
  the frozen `SessionSummary` layout is unchanged, and an older core simply
  lists without titles or previews. MCP listings include the title and
  directory, and `term_rename_session` names an agent's workspace.
- First-run configuration: launching `term` with no flags when no config
  exists (neither the XDG/`~/.config` path nor the legacy Application Support
  path) writes a commented default `config.toml` with mode `0600` in a `0700`
  directory. The first window still runs the built-in defaults, but the user
  has a complete, documented file to edit immediately. Creation failures are
  logged and never block startup.
- Window polish: `[window] padding` insets the terminal panes while the tab
  bar and background keep the full width; `[window] opacity` sets the macOS
  window alpha from 0.1 to 1; and `[background]` paints a PNG/JPEG/GIF behind
  all panes with `fit = "cover"|"contain"|"stretch"|"tile"` and its own
  `opacity`. The image is shared across splits and shows through padding;
  default-background cells render transparent over it while explicit colors,
  selections, search highlights, inline images and the cursor stay visible.
  Padding, opacity and the background image apply live on config reload.
- Font zoom is per pane: `Cmd+=`/`Cmd+-`/`Cmd+0` change only the focused pane,
  its grid and PTY size follow, and a neighbouring split keeps its own font
  size. New tabs/splits inherit the focused pane's zoom while the configured
  `font-size` remains the shared base.
- Per-style font families: `font-family-bold`, `font-family-italic` and
  `font-family-bold-italic` select installed faces for styled text. Empty
  values try the primary family's matching face and otherwise keep the primary
  face (bold synthesized, italic upright). Styled cells use their own glyph
  cache and fallback path; ligature shaping remains on regular-style ASCII
  runs so a shaped mask cannot lose the style.

- Agent control plane: `internal/control` is a headless TERM-IPC/1 client
  (list, create, attach controller/observer, send text/keys, capture visible and
  scrollback text, wait, resize, close). `term ctl` exposes it as
  `ls`, `new`, `panes`, `send`, `keys`, `capture`, `wait`, `resize` and `close`;
  sessions created by the CLI keep running after it exits.
- `term mcp` serves the same control plane over stdio for local agents using
  the official Go MCP SDK. Tools cover session/pane listing, session creation,
  send, capture, wait, resize, destructive close, read-only observe and detach.
  Agent-created sessions are controller-owned; attaching to a UI-owned session
  is read-only and writes are rejected by the core.
- Protocol: `CREATE_SESSION_EX` behind the `session-config` feature lets a
  client set a session's executable/argv, environment, cwd and scrollback;
  empty fields inherit the core config and later tabs/splits reuse it. The core
  now advertises `observer-client` and `session-config`.

- Client synchronized-output batching: with DECSET 2026 set, the client keeps
  the last presented frame and buffers damage instead of drawing partial
  updates. Resetting the mode forces a full repaint; a one-second safety timeout
  does the same if an application never resets it.
- Tab-strip overflow: the strip scrolls with the mouse wheel, the active tab is
  revealed on creation/switch, and hit testing accounts for the scroll offset.

- Client presentation config reload: `[reload] watch` (default), `cmd+alt+r`
  and SIGHUP rebuild fonts, theme, padding, opacity, background image, tab bar,
  keybindings and policy in every window without restarting sessions. A failed
  parse/validation keeps the previous settings; core-side session/worker
  settings are still not pushed.

- Client inline images: iTerm2 OSC 1337, kitty direct data (including animation
  and Unicode placeholders) and sixel now decode and composite in the Gio
  client from `EVENT` image payloads. Placement tables, frame data and virtual
  sources share the same pixel/count budgets as the v1 UI. Image replay to a
  client that attaches after placements were created is still pending.
- Session picker: launching `term` with several sessions shows a keyboard and
  mouse chooser (free, attached and `New session` rows) instead of silently
  attaching to the newest free one.
- Protocol: `inline-images` is advertised; `EVENT` image payloads replace the
  deferred error, and MaxFrame is 36 MiB so a 32 MiB image fits in one frame.

- Typing, pasting or sending a key while scrolled back now returns the pane
  to the live screen. Program output and wheel scrolling keep the user's
  viewport where it is.

- CLI help: `term --help`, `term help [command]` and `term help` now document
  the subcommands (`ls`, `attach`, `ctl`, `mcp`, `icat`) with flags, environment
  and examples. Unknown subcommands print the same help and exit 2; `term ctl`
  and `term mcp` have their own help, and extra arguments are rejected.

- Remote attach over SSH: `term attach --ssh user@host [session-id]`,
  `term --ssh user@host [session-id]` and `term ls --ssh user@host` run the
  user's ssh in batch mode and tunnel TERM-IPC/1 through a hidden
  `term __remote-proxy` on the remote side. The local Gio client renders the
  remote session with local fonts/theme/policy; closing the window detaches and
  the remote core/panes keep running. Only the SSH port is used; no listener or
  forwarding is added. Remote flags cover port, extra ssh args, remote
  environment, binary path and config path.
- Remote server deployment: the proxy mode is presentation-free and pure Go;
  a headless `term-server` package is planned. Transport follow-ups are a
  bounded async writer, compression/coalescing for slow links, ControlMaster
  reuse, remote ctl/MCP and the TUI attach fallback (ADR 0017).

- Linux: the full module, including the Gio client and `cmd/term`, now builds,
  vets and passes race tests on Ubuntu 24.04 with the documented X11/Wayland/EGL
  packages. The client was exercised under Xvfb (window, input, core/worker);
  `term ctl`, `term mcp` and `term __remote-proxy` were tested on Linux, and a
  macOS client attached to a Linux core over SSH. See `docs/LINUX.md` and the
  Linux CI job.

- `term-headless`: a pure-Go, CGO-disabled companion binary with the per-user
  core, pane worker, SSH proxy and the `ls`/`ctl`/`mcp` CLIs. `make build` now
  builds it next to the GUI; `make build-headless-linux` cross-builds a static
  Linux binary. Remote hosts need no Go toolchain, Gio, X11/Wayland or desktop
  libraries, and `term attach --ssh host` now targets `term-headless` by
  default.

### Changed

- `term` now launches the new core/client architecture by default: a detached
  per-user core owns sessions, each pane runs in a worker process, and the Gio
  client attaches with its own font/theme/policy. Closing a window detaches
  without killing shells; relaunching reattaches. The client supports terminal
  rendering, input, tabs/splits, resize, scrollback fetching, title and bell,
  selection/copy, bracketed paste, mouse reporting, scrollback search,
  background images, OSC 8 links, OSC 22/50 and local OSC 52/notification
  policy. The v1 in-process window has been removed.
- `term ls` lists live sessions with their id, tab/pane counts and whether a
  controller is attached. `term attach <id>` opens a UI window on a chosen
  session; `term attach` without an id joins the newest free session. This
  replaces the old behavior of always attaching to whichever session happened
  to come first.
- `Cmd+N`/`new-window` now opens additional windows in the same UI process, so
  macOS shows one application entry instead of one per window. Each new window
  starts a fresh session; relaunching `term` or using `term attach` is what
  reattaches to a detached one. Each window is still its own controller with
  its own core connection and detaches independently.
- `-e` keeps its run-to-completion behavior through a private ephemeral core:
  the command cannot mix with the user's persistent sessions, and closing the
  window or the command exiting ends that core.

- The M6 headless architecture now has implemented foundations: local
  transport, TERM-IPC/1 protocol with feature negotiation and pane snapshots,
  pure workspace topology, per-pane worker processes, core server, client
  connection/mirror and hidden `__core`/`__worker` roles. Headless
  core→worker→client tests pass. The default window still uses the v1
  in-process path until the UI client is cut over.

- Documented the M6 target architecture: a headless per-user core, one worker
  process per pane and UI clients that render a session with their own fonts,
  theme and policy. The proposal keeps session/worker config, client config and
  application-set session state separate; the v1 in-process architecture is
  archived under `docs/archive/` for reference. No behavior changed yet.

- Window geometry is no longer saved or restored. New windows use
  `[window] width`/`height` and the window manager chooses their position,
  matching other terminal emulators. The last working directory is still
  persisted and still seeds new sessions.
- A pane without keyboard focus — an inactive split or any pane of an
  unfocused window — now draws a hollow cursor around the cell. The configured
  block/bar/underline style belongs to the focused pane of the focused window,
  so focus is visible even when `[cursor] blink = false`.
- Split the oversized `vt`, `internal/render` and `internal/ui` sources into
  focused files, and expanded the UI tests around window/pane lifecycle,
  pointer capture, paste targeting and renderer fallback.
- Mode handling now has one `modeTable` as the source of truth for set side
  effects, DECRQM reporting, XTSAVE/XTRESTORE and reset behavior, replacing the
  duplicated switch lists; report-only modes share one store. Hot behavioral
  modes stay in the typed `Modes` struct.
- REP repeats a grapheme cluster as one cluster when mode 2027 is on, and a
  conservative row-at-a-time fast path makes long repeats about 1.6× faster
  than per-cell writes while preserving wrap, margins, insert-mode fallback and
  wide-cell clearing.
- Repository and documentation hygiene: removed the stale `REVIEW.md` and the
  unlicensed `tests/imgcat` helper and stopped tracking the root build binary
  and local reference dumps. `config.example.toml` is now checked against
  `term -dump-config` in tests. The fuzz matrix includes `FuzzParseContent` and
  `FuzzParseBplist`, and the Linux CI lane also vets and tests
  `internal/version`.
- Configuration is watched by default (`[reload] watch = true`): a settled
  `config.toml` save is applied to every window without a keypress. An invalid
  or unreadable file leaves the old configuration live and is not retried until
  the file changes again; `watch = false` disables the feature.

### Fixed

- Plain (non-bold, non-italic) text now uses the per-rune fallback chain. A
  primary family without Cyrillic or CJK glyphs (for example macOS Courier)
  used to draw its .notdef box for every such rune; the fallback font is used
  instead, as it already was for bold and italic text.

- The Dock and app-switcher icon now uses the macOS icon grid (824×824 artwork
  centered on a 1024×1024 canvas), so it renders at the same visual size as
  other applications. `make icons` regenerates the PNG, `.icns`, `.ico` and
  hicolor assets from the master artwork.
- Inline images: tightened the byte/pixel/placement caps; kitty stored images
  now charge payload plus per-image and per-frame overhead under caps of 64
  stored images and 1024 frames per image; `U=1` display spans clamp to the
  pixel caps; decoded animation roots are pruned when unplaced and unplaced
  frames are neither decoded nor ticked; oversized virtual canvases draw per
  cell from their source while normal virtual canvases stay cached; and
  translucent placements composite only on repainted rows so alpha no longer
  accumulates.
- UI: fixed a panic on an empty or closed pane, a data race while draining a
  hidden pane, stale tab indices after closing a background tab, paste
  targeting when the source pane disappears or a second paste arrives while
  one is pending, pointer capture across split boundaries, reloaded font and
  title values not reaching the frame, and `-e` reporting a user close as a
  kill failure.
- Reflow: rewrote logical-line rewrap to stream instead of materializing the
  whole line first, preserving content, wrap flags, the cursor and image
  anchors on very long lines. Reset drift: RIS and DECSTR now share the same
  default-mode and transient-state reset, so NEL's reverse-wrap suppression
  cannot survive either reset.
- Reload and shutdown: theme prevalidation on a scratch screen and fallible
  `ApplyScreen` ordering make a reload atomic; a renderer rebuild failure keeps
  the previous renderer and logs a warning instead of closing the window; a
  process-wide closing flag refuses a window registration that races `Cmd+Q`;
  and a dropped session write warns once instead of flooding the log.
- Ligature runs widen their rasterised mask when shaped advances place the
  final glyph's ink past the run's cell span, so Fira Code filenames ending in
  a stem (`banner-styled.golden`, an archive ending in `.zip`) no longer lose
  the last character at the run boundary.
- macOS printable modified chords now use the physical key instead of the
  layout character. Ctrl+D (and other Ctrl chords) work on a Cyrillic or other
  non-Latin input source, exactly like other terminal emulators. Command
  shortcuts (`cmd+c`, `cmd+v`, `cmd+alt+r`, ...) also use the physical key when
  `[keybindings]` owns them, while unbound Command chords are left to AppKit
  so Hide/Minimize/Spotlight keep working.
- The chord monitor no longer wakes Gio synchronously from AppKit's event
  dispatch; invalidation runs on a goroutine and the binding table is read from
  an atomic snapshot. This removes a main-thread re-entrancy hang when a Ctrl
  chord is pressed.

## [1.0.0-rc.4] - 2026-11-16

### Added

- Session state in `$XDG_STATE_HOME/term/state.json` (or
  `~/.local/state/term/state.json`): the last macOS window frame is restored
  on launch, clamped to a visible screen, and the last working directory seeds
  the first window.
- New tabs, splits and windows inherit the focused pane's shell working
  directory, read from `proc_pidinfo` on macOS and `/proc/<pid>/cwd` on Linux,
  with OSC 7 as a fallback. `[shell] working-directory` remains the explicit
  override.

## [1.0.0-rc.3] - 2026-11-16

### Changed

- The default configuration moved to `$XDG_CONFIG_HOME/term/config.toml`
  (or `~/.config/term/config.toml`), matching Ghostty, kitty and other CLI
  tools. The pre-XDG `Application Support` file is read only when the new
  default does not exist, so existing settings keep working.

## [1.0.0-rc.2] - 2026-11-16

### Added

- `make local` packages the app and installs it at `/Applications/term.app` for
  a one-command local upgrade.

### Fixed

- Plain (non-bold, non-italic) text now uses the per-rune fallback chain. A
  primary family without Cyrillic or CJK glyphs (for example macOS Courier)
  used to draw its .notdef box for every such rune; the fallback font is used
  instead, as it already was for bold and italic text.

- A Finder/Dock launch now starts sessions in the user's home directory instead
  of `/`, and uses the account shell from the directory service when `SHELL`
  is absent.
- Empty `LANG`/`LC_*` variables inherited from LaunchServices are dropped and a
  UTF-8 locale is derived from the macOS user locale, eliminating bash
  `setlocale` warnings at startup.
- `TERM_PROGRAM_VERSION` now comes from the build identity instead of the
  hard-coded `0.1.0`.

## [1.0.0-rc.1] - 2026-11-16

First release candidate.

### Added

- Pure, headless `vt` core: DEC ANSI parser, screen model, scrollback,
  damage tracking, reflow, grapheme clustering (mode 2027, on by default),
  truecolor/256/16 colors, styled underlines and the full SGR table.
- Terminal responses and reports: DA1/2/3, DSR, DECRQM, DECRQSS, XTGETTCAP,
  XTVERSION, rectangle checksums and XTWINOPS against a virtual window.
- OSC support: titles, palette and special colors, cwd, hyperlinks, clipboard,
  notifications, shell integration and font changes, with the security policy
  in `docs/SECURITY.md`.
- Inline graphics: iTerm2 OSC 1337, kitty direct-stream images with animation
  and Unicode placeholders, and sixel.
- macOS Gio application: tabs and splits with draggable ratios, directional
  focus, selection/copy, scrollback search, bracketed paste, mouse/focus
  reporting, IME commit text and live config reload.
- Fonts: embedded Go Mono, installed family/file loading, fallback chain,
  color emoji on macOS, programming ligatures, tab-bar font and colors.
- Configuration and themes: strict TOML defaults/validation/dump, embedded
  Ghostty/kitty theme catalogue and imported theme files.
- `term icat` image viewer with GIF animation and Unicode placeholders.
- Guided feature tour and focused OSC 22/50 walkthrough under `tests/`.
- Machine-checked protocol contract, golden screens, conformance fixtures,
  esctest2 and tuitest differential lanes, fuzzing and recorded benchmarks.

### Known limitations

- Copy mode, layout profiles and named keybinding profiles are not implemented.
- Linux packaging and color emoji rasterization are future work.
- Kitty partial-frame composition (`a=c`) is rejected; full-canvas animation
  frames are supported.
- `term icat --unicode-placeholder` shows the first animation frame only.
