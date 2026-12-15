# Architecture — M6 headless core and clients

> **Status: M6 foundation and first Gio client implemented.** The default
> `term` launch now starts/attaches to the core, renders through the client
> mirror and detaches on window close. The first client covers input/render,
> tabs/splits, resize, scrollback, selection/copy, paste, mouse, search, links,
> OSC 22/50, notifications/OSC 52 policy, background images and multiple
> windows. New windows are created in the same UI process, and `term ls` /
> `term attach <id>` choose a session from the command line. A headless control
> plane (`internal/control`, `term ctl`, `term mcp`) lets scripts and local
> agents create, drive, capture and wait on sessions; see ADR 0016. Inline
> images (iTerm2, kitty, sixel and placeholders) and the session picker are
> implemented; replaying images to a client that attaches after they were
> placed is still pending. The client reloads its presentation config live;
> core-side session settings still need a push path. The v1 in-process
> implementation has been removed; its parser, renderer and image behavior
> now lives in the packages below. This document is the review target for the
> rewrite; see
> [adr/0015-process-architecture.md](adr/0015-process-architecture.md),
> [design/CORE-PROTOCOL.md](design/CORE-PROTOCOL.md) and
> [design/CONFIG.md](design/CONFIG.md).

## Goals

- Keep sessions alive when a UI window closes or crashes.
- Let a client attach to a local or future remote core and render the session
  with its own fonts, theme, opacity, padding and policy.
- Isolate a pane's PTY/parser failure or memory use from the UI and other
  panes.
- Provide stable session/pane identity for future CLI, agent-status and
  automation features.
- Preserve the pure `vt` core, the software renderer, snapshot-based drawing,
  the TOML schema and the existing protocol conformance suite.

## Non-goals for stage 1

- Remote transport, pairing, authentication or network listeners.
- Cross-user sharing or pairing; local clients are same-UID.
- Live migration of a pane's worker code during an update (the core and UI
  update without interrupting sessions; old workers finish their panes).
- Recovering sessions after the core process itself crashes.
- OS sandboxing of workers.
- Lua or any scripting config language.
- Restoring window geometry or session layout after a machine reboot.

## Principles

1. **Three state layers, not one.**
   - Session/worker config: shell, environment, cwd, scrollback.
   - Client config: fonts, theme base, chrome, keybindings, policy.
   - Session state: application-set colors/cursor, modes, title, links, images.
2. **Core does not parse terminal output.** Workers own `vt.Screen`; core owns
   topology and lifecycle.
3. **Clients do not own sessions.** A client can disappear without ending a
   PTY.
4. **The wire is presentation-neutral.** No font bytes, opacity, padding,
   background images, keybindings or policy cross from core to client as
   instructions. Clients render state with their own settings.
5. **Explicit overrides beat defaults.** Application-set colors/cursor style
   are session state; unset entries inherit the client's config.
6. **Terminal output is untrusted.** It can update session state and request
   effects, but it can never create, control or kill another session.
7. **Local first.** Unix socket, same user, no network. Remote is a later
   protocol capability, not an accidental listener.
8. **One parser goroutine per pane.** A worker parses one pane's stream and
   returns state and response bytes; the shared invariants in `vt` remain.

## Processes

```text
term                          launcher: ensure core, attach or create, start UI
  ├─ term-core                one per user, headless, pure Go
  │    ├─ term-pane           pane 1: PTY + vt.Screen + scrollback
  │    ├─ term-pane           pane 2
  │    └─ ...
  ├─ term-ui                  Gio client; own presentation config and policy
  ├─ term ctl                 headless control CLI (list/create/send/capture/wait)
  └─ term mcp                 stdio MCP adapter for local agents
```

Control clients are ordinary local clients: they attach to a session as
with input/resize capabilities, never own a PTY, and use the same snapshots, input and
history messages as the UI. See
[adr/0016-agent-control-and-mcp.md](adr/0016-agent-control-and-mcp.md).

### Transport

The local client/core hop is a Unix socket. A remote core is reached by
`term attach --ssh host`, which runs `ssh -T host term-headless __remote-proxy`
and tunnels TERM-IPC/1 over the SSH child's stdio. The remote proxy ensures the
per-user core, writes a transport marker and copies bytes to the core socket;
the local client scans past shell startup noise and then hands the stream to
the normal handshake. SSH supplies authentication, encryption and host-key
verification. There is no listener, no port forwarding and no protocol change;
the core still accepts only same-UID local clients. See
[adr/0017-remote-attach-over-ssh.md](adr/0017-remote-attach-over-ssh.md).

The TUI fallback (`term tui`) renders a session with ANSI escapes in the
current terminal, including over SSH, without a GPU or cgo.

### Launcher

Resolves the runtime socket, removes a stale socket, starts `term-core`
detached when needed, waits for handshake, then starts `term-ui` with the
selected session (or a request to create one). The launcher owns no terminal
or session state.

### Core

Owns:

- session/tab/pane tree, IDs, split ratios, active pane, names;
- pane liveness (`starting`, `running`, `exited`, `crashed`) and exit status;
- client attachments, input/resize capabilities and the primary geometry
  client, session metadata;
- session/worker config and runtime state (last cwd);
- worker process spawn/reap and protocol version negotiation.

Does **not** own:

- `vt.Screen`, scrollback contents, modes, images, title/cwd from output;
- fonts, renderer, selection, search viewport, window geometry;
- clipboard, notification, bell, URL or paste policy.

### Pane worker

Owns one PTY and one `vt.Screen`. It:

- parses bytes with the one-parser-goroutine rule;
- maintains scrollback, modes, cursor, palette/default overrides, links,
  images and shell-integration state;
- sends full snapshots to new subscribers and damaged rows/state afterwards;
- forwards clipboard/notification/bell/title/cwd/OSC 50/OSC 22/image events to
  core, which routes them to clients;
- never reads a config file. Core passes session settings at spawn.

### UI client

Owns:

- window(s), Gio event loop, renderer, font resolution, ligatures, fallback,
  color emoji, theme base, cursor defaults, selection/search colors;
- padding, opacity, background image, tab bar;
- keybindings, input encoding against the mirror's modes, paste and clipboard
  policy, notifications, bell, URL confirmation;
- per-client viewport scroll, selection, search UI and window geometry.

It keeps a mutable client-side mirror of each attached pane implementing the
existing renderer `ScreenSource`/selection/search source contracts. It never
mutates a worker's screen.

Before attaching, the session picker and `term ls` use the optional
`session-metadata` feature: the core reports each session's active-pane title,
working directory and display name, and can ask workers for a bounded sampled
preview of the visible grid. Preview content is terminal state; the client
renders it with its own fonts and theme, and the core stores neither pixels nor
scrollback.

### Control clients (`term ctl`, `term mcp`)

`internal/control` is a headless TERM-IPC/1 client built on
`internal/client.Mirror`. It exposes session listing, creation with a
per-session command/cwd/environment, text and key input, visible/scrollback
capture, wait and close. `term ctl` is the CLI; `term mcp` is an stdio MCP
server on top of the same package. Neither has a renderer, Gio dependency or
presentation config.

A control client may attach with input (typing without changing geometry), as
an interactive client, or as a read-only observer. Shared sessions (ADR 0021)
let a UI and an agent type into the same session; resize is still arbitrated to
one grid (the smallest attached interactive client). A session created through
`CREATE_SESSION_EX` remembers its resolved worker config so later tabs and
splits match.

Terminal output remains untrusted: capture is bounded and treated as data, and
no output can invoke a control command. Control writes are scoped to sessions
the client controls and are logged by the MCP adapter (session, pane, byte/key
counts) without recording the text itself.

## Ownership matrix

| Concern | Owner |
|---|---|
| Shell program/args/env/cwd; `TERM`, `COLORTERM` | core → worker |
| Scrollback capacity | core → worker |
| Session/tab/pane topology, IDs, ratios, active pane | core |
| Pane liveness, exit code, attachment capabilities, primary geometry client | core |
| PTY, `vt.Screen`, scrollback contents, modes, title, cwd, links, images | worker |
| Fonts, line height, ligatures, fallback, emoji, zoom | client |
| Theme base palette/defaults, chrome, padding, opacity, background | client |
| Cursor style/blink defaults | client |
| Application-set palette/default/cursor/cursor-style overrides | worker → clients |
| Window geometry, viewport scroll, selection, search results | client |
| Keybindings, paste/clipboard/notification/bell/URL policy | client |
| OSC 7501 program-status records | worker (`vt`) |
| Tab/window/picker status markers and attention effects | client |
| Last working directory state | core |
| Agent/attention status | core, updated by worker events/control API |

`[design/CONFIG.md](design/CONFIG.md)` maps every current option.

## Session and client lifecycle

### Launch and attach

1. Launcher connects to the runtime socket or starts core detached.
2. Core reports existing sessions. With none, launcher creates a session with
   one pane. With one, it attaches by default; with several, it opens a picker
   or attaches to the most recently used.
3. Client handshake: protocol, capabilities, input/resize mode, grid and
   cell size and query baseline (base colors + default cursor style/blink).
4. Core sends session topology and a full snapshot for each pane.
5. Client renders; damaged rows/state arrive as the worker parses output.

### Detach

Closing a window, losing the UI socket or choosing `detach`:

- removes the client from the core, cancels its policy prompts and pending
  clipboard reads;
- does not resize or kill PTYs;
- leaves tabs/splits/panes alive;
- the primary resize client leaves: core keeps the last query baseline and
  moves the primary to another resize-capable client, or clears it.

### Session end

- A child exiting marks its pane `exited`; a worker/socket failure marks it
  `crashed`.
- Core removes a pane after the session's close policy runs (immediate for a
  clean child exit; error state shown long enough for clients).
- Last live pane removed → session removed.
- No sessions remain → core exits; attached clients receive session-closed and
  close their windows.

### Graceful core handoff

A new UI binary replaces a running core without ending sessions (ADR 0020). The
old core quiesces each worker at a frame boundary, sends the workspace state
and the listener/worker descriptors over `SCM_RIGHTS`, and waits for the new
core to adopt the workers and acknowledge. Clients receive `HANDOFF`, keep
their windows, reconnect and reattach; terminal state never leaves the
workers. A failed handoff resumes the old core. Workers run their original
code until their pane exits; live worker migration is a later feature.

### File transfer

`term cp --ssh`, the MCP upload/download tools and a UI drag target move one
file over a dedicated core connection (ADR 0022). Paths are relative to the
session's working directory; chunks are acknowledged, hashed and renamed
atomically. The terminal stream and images are not affected.

### In-window attach

A `term attach` started inside a pane replaces that window's session instead
of opening a new window, using a same-user client control socket and a
per-window session stack (ADR 0023); `--destroy` removes the attached session
when the view closes. `cmd+alt+w` returns to the previous session.

### Failures

| Failure | Behavior |
|---|---|
| UI crash/disconnect | core keeps sessions; new UI attaches |
| Pane worker crash | pane `crashed`; other panes/core/UI unaffected |
| Core crash | workers exit on channel EOF; sessions are lost |
| App update with live sessions | graceful handoff to the new core; sessions survive |
| Takeover fails | old core resumes workers and keeps serving |
| Stale socket | launcher removes it after a failed connect and starts core |
| Old core that predates handoff | warning; it keeps serving until its sessions end |
| Clipboard prompt client gone | cancel/deny the request; never leave the worker waiting forever |

`detached` is a client relationship, not a stale session. Only exited/crashed
workers are unhealthy.

## Configuration

The TOML schema stays shared and strict. The split is by consumer, not syntax:

- **Session/worker config:** `[shell]`, `[env]`, `scrollback`, cwd/state rules.
- **Client config:** fonts and styles, `[theme]` base, `[cursor]` defaults,
  `[window]`, `[background]`, `[tabbar]`, `[broadcast]`, `[keybindings]`,
  `[clipboard]`, `[notifications]`, `[bell]`, `[paste]`, `[selection]`,
  `[search]`, `[reload] watch` for presentation settings.

Locally both processes may load the same file and consume their sections. A
remote core uses its own file; each client uses its local file. No client
config crosses the wire.

First-run creation remains a local launcher/client concern. A remote core
needs an explicit session config bootstrap, which is outside stage 1.

## State and rendering

The worker sends **terminal state**, not pixels:

- full pane snapshot on attach: visible cells, scrollback metadata, cursor,
  modes, title/cwd, palette/default/cursor overrides, link table, images,
  reverse-video state;
- damaged rows and state deltas afterwards;
- history row ranges on request for client-side search;
- events for title, bell, notifications, clipboard, OSC 50/22, cwd, shell
  integration, agent status, image data and exit.

The client mirror implements the renderer/selection/search source contracts.
The existing `internal/render` draws the mirror with the client's fonts and
theme, so selection/search highlighting, cursor styles, ligatures, emoji,
background images and damage repaint continue to work client-side.

Why not worker-rendered pixels: it would move fonts, emoji, ligatures,
selection/search highlighting and background compositing into every worker,
destroy the client-owned presentation boundary and duplicate font work over
IPC. Cell/damage streaming costs a new wire format but preserves the renderer
and each client's identity.

Images are decoded and budgeted client-side. Workers retain enough placement
data to replay active images to a reattaching client. Current `vt` image event
state may need a bounded replay buffer or a snapshot representation.

Input encoding stays client-side for stage 1: the mirror carries application
cursor, mouse, bracketed-paste, kitty and modifyOtherKeys modes, and the client
uses the existing `internal/input` path. The client sends encoded bytes plus
focus/paste semantics. Moving encoding into workers remains possible later if
mode synchronization becomes a problem.

## Resize and multiple clients

- Only resize-capable clients drive pane grid and pixel size. With several,
  the session grid is the smallest requested grid per pane (ADR 0021); pixel
  metrics are a hint from the most recent resize request.
- Cell metrics come from the clients' fonts; core/worker never need font files.
- Detached sessions keep their last size.
- Attach may resize to the new geometry; the worker resizes the VT screen and
  PTY in the existing ordered resize path.
- Read-only and input-only clients render the session grid (letterbox/scale as
  the client chooses); they do not resize it. Active tab/pane is per client.
- Window geometry is always client-owned; tab/split topology is core-owned.

## IPC and security

Local Unix domain socket in a `0700` runtime directory, `0600` socket, same-UID
peer check (macOS `LOCAL_PEERCRED`, Linux `SO_PEERCRED`). Framing is
length-prefixed binary; see [design/CORE-PROTOCOL.md](design/CORE-PROTOCOL.md).

- No TCP listener in stage 1.
- Protocol compatibility is major.minor plus named feature negotiation. New
  optional features are used only when both sides advertise them; a minor
  version alone never implies support, and baseline message layouts are frozen
  within a major. Client 1.5 against core 1.0 keeps the 1.0 terminal contract and
  simply hides/refuses newer features.
- Unnegotiated optional requests get an `unsupported_feature` error; unnegotiated
  events may be ignored; unknown baseline messages and malformed framing close
  the connection.
- Control commands are local-client only; terminal output cannot invoke them.
- Worker channels are inherited socketpairs/pipes, not filesystem endpoints.
- Workers validate frame sizes and never reflect unbounded input.
- Policy effects are client-side. A request with no attached resize client is
  denied/cancelled and bounded.
- Per-pane isolation is crash/memory isolation, not a security sandbox. A
  compromised worker still has the shell's user permissions.

## Packaging and cgo

- `term-core` and `term-pane` should be pure Go so they can run headless on a
  server. The Gio/AppKit client keeps cgo.
- A single launcher binary may expose hidden core/worker modes; separate helper
  binaries inside the app bundle are preferred if cgo initialization or
  signing requires it.
- Core must be detached from the parent terminal/app (own session) and log to
  a bounded file/unified log.
- App bundle helpers need names, signatures and update compatibility with the
  client protocol.

## Testing and performance gates

Every milestone has a parity gate:

- core state-machine tests: create/split/close/exit/crash/detach/attach,
  stale socket, auto-exit;
- protocol golden frames and fuzz targets: chunk boundaries, truncation,
  overlarge frames, unknown message types, version mismatch;
- worker integration: PTY, resize/SIGWINCH, output throughput, binary garbage,
  child exit, image/link replay;
- client mirror tests: damage application, cursor/modes, explicit-override
  resolution, search/selection;
- two-client test: different fonts/themes attached to one session, shared
  input, smallest-grid resize, primary
  resize, query baseline;
- security tests: socket mode, peer check, no network, policy timeout;
- performance: attach latency, input latency, output MB/s, frame cadence,
  memory per pane/process, detach/attach churn.

Record benchmarks before/after and add a process-count/memory table to
`benchmarks/README.md`.

## Migration

- Keep the v1 path until the new core/client path reaches parity; do not mix
  session ownership inside one window.
- Build the protocol and headless core first with fake clients; then port UI
  rendering, input and policy in feature slices.
- A feature flag or separate command may run the new path during development.
- Cut over only after the parity checklist, crash tests, config reload tests
  and benchmarks pass. Then remove the in-process ownership path and move this
  document out of design status.

## Open decisions

- Query baseline: pushed by the resize-capable client (implemented); the
  canonical fallback remains for a detached session.
- Whether the core or client owns first-run config creation in remote mode.
- Whether `font-osc50` is stored as session state with the client deciding to
  honor it (proposed) or is purely client-local.
- Live worker migration (PTY + full screen state) after an update; deferred by
  ADR 0020 (old workers finish their panes).
- Worker adoption/recovery after core restart (explicitly later).
