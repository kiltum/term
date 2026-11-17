# 0015. Headless core, pane workers and UI clients

- Status: proposed
- Date: 2026-11-17
- Supersedes: —

## Context

The v1 implementation is one process per window. The Gio UI owns the window,
tabs and panes, and every pane's PTY, `vt.Screen`, renderer and policy live in
that process. Closing the window ends the shells. The snapshot boundary already
keeps shaping and rendering outside the session lock, but session lifetime is
still tied to the UI.

Users are asking for capabilities that the current model cannot provide without
a redesign:

- close/reopen the UI without killing builds, shells or agent sessions;
- script and inspect sessions from a CLI;
- attach a client with its own fonts, theme, opacity and policy to a core
  running elsewhere;
- isolate a pane failure or memory leak from the rest of the terminal;
- report agent status and route attention to the right pane.

These are session and control-plane features, not more VT sequences. The
target model is closer to `screen`/tmux than to a single-process terminal.

## Decision

Split the application into three roles:

1. **Core** (`term-core`, one per user, headless and pure Go): owns the
   workspace model, session/tab/pane topology, liveness, session/worker
   configuration, client attachments and lifecycle. It never parses terminal
   output.
2. **Pane worker** (one per pane, pure Go): owns the PTY, `vt.Screen`,
   scrollback, modes, images, title, cwd and shell integration. It parses
   untrusted output and exposes a pane-scoped state/damage stream.
3. **UI client** (Gio): owns windows, fonts, renderer, theme base, selection,
   search viewport, keybindings and all presentation/policy decisions. It
   connects to a core, attaches to a session and renders the session with its
   own settings.

The first release of this architecture is **local only**: one per-user core on
a Unix domain socket, one controller client, no remote transport and no network
listener. The protocol is designed so remote attach, observers and additional
clients can be added without a format break.

The protocol is presentation-neutral. Core and workers send terminal state,
never font bytes, opacity, padding, background images, keybindings or UI
policy. Clients send geometry, capabilities and encoded input; they never own
session liveness.

## Configuration and state split

Three categories are kept separate:

- **Session/worker config**, read by core and passed to workers: shell, args,
  environment, cwd, scrollback and session limits.
- **Client config**, read by each UI: fonts, line height, fallback, emoji,
  theme base, selection/search colors, cursor defaults, window/background/
  padding/opacity, tab bar, keybindings, clipboard/notification/bell/paste/URL
  policy and reload watching for presentation settings.
- **Session state**, owned by core/workers and streamed to clients: modes,
  title, cwd, palette/default-color and cursor-style overrides set by the
  application, OSC 50 requests, hyperlinks, images and shell-integration state.

Application-set colors and cursor style need an explicit "set" marker. A
client's theme is the default for unset entries; an OSC 4/10/11/12 or DECSCUSR
value overrides it and is shared by every client. Palette/default-color
queries answer from session overrides plus the current controller's pushed
baseline, falling back to a canonical baseline when no controller is attached.
This keeps dark/light detection aligned with the active client without sending
whole UI configs to the core.

The TOML schema stays shared and strict. Locally both processes read the same
file, each consuming only its sections. A remote core reads its own session
config; each client reads its own local config. Workers never read config
files; core passes their settings at spawn.

## Protocol and safety

- Client ↔ core: Unix `SOCK_STREAM` in a `0700` runtime directory, `0600`
  socket, same-UID peer check, versioned binary framing.
- Compatibility is `major.minor` plus a bounded list of named features with
  additive versions. Both sides advertise; only the intersection is used.
  Minor adds optional messages, never changes an existing message layout or
  meaning. Ignoring unknown commands is a safety valve for events, not the
  compatibility mechanism.
- Core ↔ worker: socketpair/pipes passed at spawn; no filesystem endpoint.
- Full pane snapshot on attach; damaged rows and state changes afterwards.
- Damage is coalesced by the worker. With no interested client, a worker keeps
  parsing the PTY and keeps only its dirty state; it does not stream rows or
  block the shell.
- Clipboard, notifications, URL opens and similar effects are client policy.
  A worker request with no attached controller is denied/cancelled rather than
  left waiting forever.
- Control commands are available only to authenticated local clients, never
  triggered by terminal output.
- Per-pane processes provide crash and memory isolation. They are **not** a
  security sandbox: a compromised worker still runs as the user, like the
  shell it supervises.

## Lifecycle

- `term` (the launcher) connects to the per-user core, starting it detached if
  the socket is absent or stale, then opens a UI client.
- Closing a UI window detaches that client. Panes and sessions continue.
- A session ends when its last live pane exits or is closed. When no sessions
  remain, core exits.
- A worker that dies unexpectedly marks its pane `crashed` and notifies
  clients; it is not treated as a detached session.
- Stage 1 does not recover sessions after a core crash. Workers exit when their
  core channel closes. Core crash recovery/worker adoption is a later decision.
- `close-pane` and `close-tab` still terminate processes. A separate
  `detach`/window-close path only disconnects the client. `quit` semantics must
  be split into detach and shutdown before cutover.

## Consequences

Benefits:

- sessions survive UI crashes and deliberate detach;
- clients can differ in fonts, theme, opacity and policy, including remotely;
- a pane failure is contained;
- a stable control/automation plane can be built on the same core;
- `vt`, `internal/render`, `internal/input` and the config schema are reused.

Costs:

- a new IPC protocol, client mirror, process supervision and version
  negotiation;
- image replay, mode synchronization and config reload now cross processes;
- process count and memory grow with panes;
- tests must cover process crashes, stale sockets and detach/attach;
- the UI stops owning sessions, so every current UI path that reads
  `session.Session` directly must move behind the client model.

## Alternatives considered

- **Keep one process and add a detach daemon later.** Rejected: session
  ownership would be rewritten twice, and remote clients would inherit the
  wrong boundaries.
- **One worker per tab.** Rejected for the first cut: one pane's bug or memory
  leak would take down its neighbours, and tab geometry is core metadata, not
  terminal state. The pane protocol remains multiplexable if process count
  later argues for grouping.
- **Worker renders pixels; client is a dumb presenter.** Rejected: it would
  move fonts, ligatures, emoji, selection, search highlighting, cursor styles
  and background compositing into every worker and lose client-owned
  presentation.
- **Client owns input encoding.** Kept for stage 1: the client mirror carries
  modes and the existing `internal/input` path stays testable. The protocol
  can move encoding into workers later if mode synchronization proves costly.
- **Lua config.** Rejected: TOML remains the data-only config; automation goes
  through the control protocol.
- **Remote first.** Rejected: local lifecycle, IPC and crash behavior must be
  stable before adding authentication, transport and remote trust.

## Follow-up documents

- [../ARCHITECTURE.md](../ARCHITECTURE.md) — target architecture.
- [../design/CORE-PROTOCOL.md](../design/CORE-PROTOCOL.md) — wire contract.
- [../design/CONFIG.md](../design/CONFIG.md) — option ownership.
- [../ROADMAP.md](../ROADMAP.md) — milestones and parity gates.
