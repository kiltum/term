# TERM-IPC/1 — core/client and core/worker protocol

Status: **draft for review (M6)**. Not implemented. The current tree uses
in-process sessions; see [../archive/ARCHITECTURE-v1-in-process.md](../archive/ARCHITECTURE-v1-in-process.md).

This document defines the local protocol between the headless core, UI clients
and pane workers. It is deliberately presentation-neutral: the wire carries
session topology, terminal state and events, never fonts, opacity, padding,
background images, keybindings or UI policy.

## 1. Transport

### Client ↔ core

- Unix `SOCK_STREAM` at a per-user runtime path, for example
  `$XDG_RUNTIME_DIR/term/core.sock` or `$TMPDIR/term-$UID/core.sock` on macOS.
- Runtime directory `0700`; socket `0600`; same-UID peer check is mandatory
  (`LOCAL_PEERCRED` on macOS, `SO_PEERCRED` on Linux).
- No TCP/UDP listener in stage 1.
- One core per user. A failed connect to a socket file means stale: remove it
  under a lock and start a new core.

### Core ↔ worker

- A socketpair or a pair of pipes created at spawn and passed as inherited file
  descriptors. Workers have no filesystem endpoint and do not listen.
- Worker exits when its channel closes or core reaps it. Stage 1 does not
  support adopting a worker after a core crash.

## 2. Framing

All messages use:

```text
u32 payload_len        little-endian, includes type + payload
u8  type
u8  flags              reserved, must be 0
u8  reserved[2]        must be 0
payload[payload_len-4]
```

- `payload_len` is bounded by `MaxFrame` (proposed 4 MiB). Larger state is
  chunked into row/block frames.
- Unknown type or nonzero reserved bits: reject the frame; do not echo it.
- Strings are `u32 len + UTF-8`. Invalid UTF-8 closes the connection with a
  protocol error.
- Integers are little-endian. IDs are `u64`.
- No JSON on the data path. CLI `--json` is a separate output format.

## 3. Handshake and versioning

### Client → core

```text
HELLO {
  magic: "TERMIPC\0"
  protocol: u16 = 1
  min_version: u16
  client_id: u64            0 = assign one
  capabilities: u32         bit flags
  attach_mode: u8           0 = controller, 1 = observer
  grid: {cols: u16, rows: u16}
  cell_px: {w: u16, h: u16}
  query_baseline: optional QueryBaseline
  client_name: string
}
```

`QueryBaseline` is the client's base default fg/bg/cursor, base palette and
default cursor style/blink for answering application color and cursor queries.
It is not used to render other clients or stored as UI config. An observer may
omit it; the controller should provide it.

### Core → client

```text
HELLO_OK {
  protocol: u16
  core_version: string
  features: u32
  client_id: u64
  sessions: [SessionSummary]
}
```

Version mismatch: core returns `ERROR{code=unsupported_version, supported=[..]}`
and keeps the connection open only long enough to read the error. No partial
protocol fallback.

### Core → worker

```text
WORKER_INIT {
  protocol: u16
  pane_id: u64
  config: SessionConfig     // shell, args, env, cwd, scrollback, term
  grid: {cols,rows}
  cell_px: {w,h}
  log_level: u8
}
```

Worker replies `WORKER_READY{pane_id, pid, protocol}` or `WORKER_FATAL{code,
message}`. Workers never load config files.

## 4. Identifiers and terminology

- **Session**: a persistent workspace with tabs and panes. `SessionID`.
- **Tab**: a split tree of panes. `TabID`.
- **Pane**: one PTY and one `vt.Screen`. `PaneID`.
- **Client**: one UI connection. `ClientID`.
- **Controller**: the single client allowed to resize and provide input. Other
  clients are observers in stage 1.
- IDs are assigned by core, never reused within a core lifetime. A restarted
  core starts a new epoch; clients must not assume cross-core identity.

## 5. Session/topology messages

Client → core:

| Message | Fields | Notes |
|---|---|---|
| `LIST_SESSIONS` | — | returns summaries |
| `CREATE_SESSION` | name, initial grid/cell size | core starts one pane with server session config |
| `ATTACH` | session_id, attach_mode, grid/cell size, query_baseline? | reply `ATTACHED` + snapshots |
| `DETACH` | — | closes this client's attachment; no PTY impact |
| `CREATE_TAB` | session_id | core creates a tab with one pane |
| `SPLIT_PANE` | pane_id, direction (right/down) | core starts a new pane |
| `CLOSE_PANE` | pane_id | destructive; closes PTY |
| `CLOSE_TAB` | tab_id | destructive |
| `MOVE_PANE` | pane_id, target_tab_id, direction/ratio | optional in M6.1 |
| `SET_RATIO` | node_id, ratio | core validates clamps |
| `SET_ACTIVE_PANE` | pane_id | per session; controller only |
| `SET_CONTROLLER` | client_id | core policy; explicit promotion |
| `SET_PANE_SIZE` | pane_id, cols, rows, cell_px | controller only; core orders VT then PTY resize |
| `PANE_INPUT` | pane_id, bytes | encoded key/mouse/paste bytes from client |
| `PANE_FOCUS` | pane_id, focused bool | focus reporting handled by worker |
| `SET_QUERY_BASELINE` | colors, default cursor style/blink | controller only; used only for terminal query replies |
| `PANE_SCROLL_REQUEST` | pane_id, first_doc_row, max_rows | for search/clipboard history |
| `POLICY_REPLY` | request_id, allowed, data? | clipboard/notification confirmation |
| `SHUTDOWN` | mode=all | explicit destructive shutdown; local admin only |

Core → client:

| Message | Fields | Notes |
|---|---|---|
| `SESSION_LIST` | summaries | includes attached controller count |
| `ATTACHED` | session_id, topology, pane IDs | then full snapshots |
| `TOPOLOGY` | full tab/pane tree, ratios, active | on change |
| `PANE_CHANGED` | pane_id, state running/exited/crashed, exit code | liveness |
| `PANE_FULL` | pane_id, snapshot block(s) | full state on attach/resync |
| `PANE_DAMAGE` | pane_id, rows, cursor/modes flags | damaged rows follow in `PANE_ROWS` |
| `PANE_ROWS` | pane_id, row blocks | chunked cell data |
| `PANE_STATE` | pane_id, cursor/modes/palette/cursor-style/title/cwd | deltas |
| `PANE_HISTORY` | pane_id, rows | response to scroll request |
| `EVENT` | pane_id, kind, payload | title/bell/notify/clipboard/OSC50/OSC22/image/cwd/agent |
| `POLICY_REQUEST` | request_id, kind, payload | to controller; timeout enforced |
| `SESSION_CLOSED` | session_id, reason | client closes window or shows empty state |
| `ERROR` | code, message, request_id? | protocol or command failure |

`CLOSE_PANE`, `CLOSE_TAB`, `SHUTDOWN` must never be reachable from a worker
event or terminal output. Only a client control message or local CLI can issue
them.

## 6. Pane snapshots

### Full snapshot

```text
PANE_FULL {
  pane_id: u64
  generation: u64          // increments on full/size change
  cols, rows: u16
  scrollback: u32
  first_doc_row: u64       // absolute document row for row block 0
  cell_size_px: {w,h}
  cursor: {x,y,visible,style,blink}
  modes: ModeState
  title: string
  cwd: optional string
  reverse_video: bool
  colors: ColorState
  links: LinkTable
  row_blocks: ...
  images: [ImageReplay]
}
```

Rows are sent in bounded blocks (for example 64 rows) with
`PANE_ROWS{first_row, count, cells...}`. A full snapshot is resumable only by
requesting a new full snapshot; partial fulls are not applied.

### Cell encoding

Each cell carries:

- width marker (`1`, `2`, continuation) and flags;
- rune or cluster reference; cluster strings live in a bounded string table;
- attributes (bold, faint, italic, underline style, blink, reverse, conceal,
  strike, overline, protected/DEC-protected);
- foreground/background/underline color (default, indexed, RGB);
- hyperlink id (0 = none), image/placeholder reference;
- no font, glyph id, pixel color or renderer data.

A client mirror applies rows and state to its own renderer. The wire must not
depend on a particular font or cell width; a client with a different font still
receives a grid sized by the controller. Cell width in the grid is terminal
state; pixel metrics are controller hints for renderer layout and XTWINOPS.

### Color state

```text
ColorState {
  default_fg:    optional RGB   // unset = client base
  default_bg:    optional RGB
  cursor_color:  optional RGB
  palette:       [optional RGB; 256]  // unset = client base entry
}
```

`optional` is an explicit set flag. OSC 110/111/112/104 reset an entry to
unset, not to a concrete core color. The client resolves unset entries from its
own config. Application-set entries are shared by all clients.

Cursor style/blink use the same pattern: an explicit application override vs
client default.

### Query baseline

The controller client pushes `QueryBaseline` in `HELLO`/`ATTACH` and on theme
reload. Core stores it for `OSC 4/10/11/12;?` replies. On controller detach,
core keeps the last baseline (bounded) or falls back to canonical xterm. This
is the only presentation-derived value that affects terminal replies; it is
not rendering config.

### Images and links

- Link table maps small IDs to sanitized parameters and URI. Cells reference
  IDs; clients underline and confirm clicks locally.
- Images are sent as bounded `EVENT_IMAGE` payloads plus placement metadata.
  Workers retain active placement state so `PANE_FULL` can replay them to a
  reattaching client without retaining an unbounded stream history.
- Existing `vt` image caps still apply at the worker and client.

## 7. Worker protocol

Core ↔ worker uses the same framing with worker-specific types. Core sends:

- `WORKER_INIT`;
- `WORKER_INPUT{pane_id, bytes}`;
- `WORKER_RESIZE{pane_id, cols, rows, cell_px}`;
- `WORKER_SNAPSHOT_REQUEST{pane_id, generation}`;
- `WORKER_HISTORY_REQUEST{pane_id, first, count}`;
- `WORKER_POLICY_REPLY{request_id, allowed, data}`;
- `WORKER_SET_INTEREST{pane_id, want_damage bool}`;
- `WORKER_SHUTDOWN`.

Worker sends:

- `WORKER_READY`;
- `WORKER_FULL` / `WORKER_DAMAGE` / `WORKER_ROWS` / `WORKER_STATE`;
- `WORKER_EVENT` (title, bell, notification, clipboard request, OSC 50/22,
  image, cwd, shell integration, agent status);
- `WORKER_EXIT{status, signal}`;
- `WORKER_ERROR{code, message}`.

The core relays relevant state/events to clients; it does not parse cells.
`SET_INTEREST` lets a detached session stop streaming damage while the worker
continues to parse PTY output. On attach, core requests a full snapshot.

## 8. Flow control and backpressure

- The worker always drains the PTY; it never stops reading because a client is
  slow.
- With no interested client, the worker keeps state and marks it dirty; it does
  not queue unbounded row frames.
- With `want_damage`, the worker coalesces dirty rows and sends the newest
  state. If a client/core backlog exceeds a bounded queue, intermediate damage
  is dropped and a full snapshot is queued instead.
- A slow client cannot block pane parsing or the shell. It may be detached or
  throttled; observability records dropped/coalesced frames.
- Policy requests have a timeout. No attached controller → deny/cancel
  immediately for clipboard; ignore bell/notification; store title/cwd.

## 9. Resize, input and controller rules

- Only the controller may `SET_PANE_SIZE`, `PANE_INPUT` or change active pane.
- Core orders resize as today: apply VT dimensions, then PTY winsize (raising
  SIGWINCH), then notify clients of the new grid/generation.
- Detached sessions keep their last grid. On attach, the controller may resize;
  observers follow the controller's grid.
- Input is already encoded by the client using the mirror's modes. Core does
  not reinterpret bytes and does not expose a command interpreter over the
  pane data path.
- Paste confirmation and clipboard reads remain client-side; the client sends
  paste bytes only after its policy allows.

## 10. Security requirements

- Socket directory `0700`, socket `0600`, same-UID peer credentials. Reject
  other users before reading the protocol.
- No network listener; no `--listen` in stage 1.
- Frame length/string/count caps; reject oversized snapshots; no unbounded
  allocation from peer lengths.
- Worker connections are inherited descriptors, not discoverable sockets.
- A worker may not issue topology/control commands. Core validates every
  client command against IDs it owns and the controller role.
- Terminal output cannot trigger `SHUTDOWN`, `CLOSE_*`, `SET_CONTROLLER` or
  `PANE_INPUT`.
- Remote stage adds pairing, authentication, encryption and authorization;
  none of it is implied by this protocol.

## 11. Testing contract

- Golden encoded frames for full/damage/state/event messages.
- Fuzz every decoder against truncation, chunk boundaries, overlarge lengths,
  invalid UTF-8, duplicate IDs and unknown types.
- Chunking: the same snapshot must decode identically when split at any byte
  boundary.
- Integration: real PTY, detach/attach, resize, worker crash, core exit,
  stale socket, policy timeout, image replay, search history.
- Two-client: controller/observer, different fonts/themes, query baseline,
  promotion.
- Race detector on core, workers and client mirror.
- Performance: attach time, output MB/s, input latency, memory per pane,
  process count, frame coalescing under a slow client.

## 12. Sequence sketches

### Attach

```text
client: HELLO(capabilities, grid, cell_px, query_baseline)
core:   HELLO_OK(sessions)
client: ATTACH(session, controller, size, baseline)
core:   ATTACHED(topology)
core:   PANE_FULL(pane 1), PANE_FULL(pane 2) ...
client: PANE_INPUT / SET_PANE_SIZE / ...
core:   PANE_DAMAGE + PANE_ROWS / PANE_STATE ...
```

### Detach and reattach

```text
client: DETACH
core:   set interest off for panes; worker keeps parsing, no damage stream
...      shell/build continues
new UI: HELLO/ATTACH
core:   WORKER_SNAPSHOT_REQUEST for each pane
worker: WORKER_FULL with current scrollback/cursor/modes/images
core:   PANE_FULL to the new client
```

### Worker crash

```text
worker → core: channel EOF
core:   PANE_CHANGED(pane, crashed)
core:   topology update / optional close after policy
client: shows crashed state; other panes continue
```

## 13. Open items

- Exact cell block layout and cluster table encoding; keep the first version
  simple and measurable.
- Full-snapshot size limits and chunking policy for large scrollback.
- Whether history rows are streamed or fetched in pages by search.
- Image replay bounds and whether decoded pixels are ever shared.
- Controller promotion policy for observers.
- Protocol version 1 feature flags for remote/observer readiness.
