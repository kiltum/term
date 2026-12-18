# TERM-IPC/1 — core/client and core/worker protocol

Status: **implemented (M6) for the local client/core/worker path**. The v1
in-process implementation has been removed.
`CREATE_SESSION_EX`, `observer-client`, `session-config`, `session-metadata`,
`program-status`, `session-delete`, `shared-session`, `core-handoff` and
direct file transfer are implemented. The registry below marks planned
features explicitly.

This document defines the local protocol between the headless core, UI clients
and pane workers. It is deliberately presentation-neutral: the wire carries
session topology, terminal state and events, never fonts, opacity, padding,
background images, keybindings or UI policy.

## 1. Transport

### Client ↔ core

- The local transport is a Unix `SOCK_STREAM` at a per-user runtime path, for
  example
  `$XDG_RUNTIME_DIR/term/core.sock` or `$TMPDIR/term-$UID/core.sock` on macOS.
- Runtime directory `0700`; socket `0600`; same-UID peer check is mandatory
  (`LOCAL_PEERCRED` on macOS, `SO_PEERCRED` on Linux).
- No TCP/UDP listener in stage 1.
- One core per user. A failed connect to a socket file means stale: remove it
  under a lock and start a new core.
- A remote client may reach the same framing through an SSH stdio tunnel
  (`term attach --ssh host`): the local side spawns
  `ssh -T host term-headless __remote-proxy` (the full `term` binary also
  supports the hidden mode), the marker `TERM-REMOTE/1\n` separates
  remote shell startup output from the first frame, and the proxy copies bytes
  to the core's Unix socket. SSH is the authenticated, encrypted transport; no
  network listener or forwarding is added. The protocol bytes are unchanged.

### Core ↔ worker

- A socketpair or a pair of pipes created at spawn and passed as inherited file
  descriptors. Workers have no filesystem endpoint and do not listen.
- The worker channel is the lifetime authority: workers exit when it closes or
  the core reaps them. Parent PID is not used because adopted workers are
  reparented to launchd during a core handoff ([ADR 0024](../adr/0024-cross-version-core-worker-gui.md)).
  Socketpair descriptors and the inherited worker fd 3 are close-on-exec so
  shell children cannot leak the channel.
- The worker message set shipped in v1.1.0 is the frozen baseline. New worker
  messages and fields are feature-gated through `WORKER_INIT.features` and
  `WORKER_READY.features`; old cores and old workers both remain valid peers.
  A new worker arms a liveness watchdog on the first `WORKER_PING` so a lost
  core cannot leave an orphan spinning after the channel reader is wedged.

## 2. Framing

All messages use:

```text
u32 payload_len        little-endian, includes type + payload
u8  type
u8  flags              reserved, must be 0
u8  reserved[2]        must be 0
payload[payload_len-4]
```

- `payload_len` is bounded by `MaxFrame` (36 MiB, the 32 MiB image payload cap
  plus metadata). Larger state is chunked into row/block frames.
- Unknown type or nonzero reserved bits: reject the frame; do not echo it.
- Strings are `u32 len + UTF-8`. Invalid UTF-8 closes the connection with a
  protocol error.
- Integers are little-endian. IDs are `u64`.
- No JSON on the data path. CLI `--json` is a separate output format.

## 3. Handshake and versioning

The protocol uses **major.minor** plus explicit **feature negotiation**. Version
numbers are the compatibility frame; feature names are the authority for
optional capabilities. A client and core with different minors must still run
the common baseline, and a new feature is never attempted unless both sides
advertised it.

### Version semantics

- **Major** changes for incompatible framing, baseline message layout or
  meaning. Peers must have the same major to connect.
- **Minor** increments only for additive, optional capabilities. The baseline
  message set and the meaning of existing messages are frozen within a major.
- A new minor may add new message types and features. It may not change an
  existing message's binary layout or semantics. If an existing message must
  gain a field or change meaning, bump the major or define a new optional
  message behind a feature.
- Patch/build numbers are not on the wire; `core_version` is diagnostic only.
- The effective minor is `min(client.minor, core.minor)`. It is informational:
  optional behavior is still gated by the negotiated feature set.
- An unknown feature in either handshake is ignored. It is not an error.

### Handshake

```text
Feature { name: string, version: u16 }   // e.g. "file-transfer", 1
Limits {
  max_frame: u32
  max_rows_per_frame: u16
  max_snapshot_bytes: u32
  max_image_bytes: u32
  image_formats: u32                     // bit flags; 0 = core/baseline only
}
```

`Feature.version` is additive. If both sides advertise the same name, the common
version is the lower one. A feature name identifies a contract; an incompatible
change gets a new feature name or a new major.

```text
HELLO {
  magic: "TERMIPC\0"
  major: u16 = 1
  minor: u16 = 0
  features: [Feature]       // bounded; unknown names ignored
  limits: Limits            // what this client can receive
  client_id: u64            0 = assign one
  attach_mode: u8           0 = controller, 1 = observer
                            (2 = input, 3 = interactive are ATTACH-only and
                            gated by shared-session; 4 = transfer is
                            ATTACH-only and gated by file-transfer)
  grid: {cols: u16, rows: u16}
  cell_px: {w: u16, h: u16}
  query_baseline: optional QueryBaseline
  client_name: string
}
```

`QueryBaseline` is the client's base default fg/bg/cursor, base palette and
default cursor style/blink for answering application color and cursor queries.
It is not used to render other clients or stored as UI config. An observer may
omit it; a resize-capable client should provide it.

```text
HELLO_OK {
  major: u16
  minor: u16
  features: [Feature]       // what the core can provide/understand
  limits: Limits            // what the core can receive
  core_version: string      // diagnostic
  client_id: u64
  sessions: [SessionSummary]
}
```

Each side must respect the peer's `limits` when sending and must enforce its
own limits when receiving. Limit violations are protocol errors; they are not
silently truncated.

### Compatibility examples

- **Client 1.5, core 1.0.** Common major 1, effective minor 1.0, common features
  empty. File transfer is unavailable and the client disables or hides it.
  Basic terminal, tabs, panes, input, resize and snapshots work.
- **Client 1.0, core 1.5.** Core sees no client file-transfer feature, so it
  does not offer file transfer and sends only baseline messages the client
  knows. The core must remain usable with old clients.
- **Both 1.5 with `file-transfer` v1.** The feature is usable; the client may
  send its commands and the core may reply.
- **Client 1.5, core 1.3 with a backported feature.** The feature bit wins over
  the minor number. Minor is not a substitute for negotiation.

### Feature registry

Feature names are lowercase kebab-case. A feature entry must name its direction
and the messages it gates. This registry grows by minor version; an incompatible
change gets a new name or a new major.

| Feature | Direction | First shipped | Gates |
|---|---|---|---|
| `observer-client` | client → core | 1.0 (implemented) | attach mode observer, read-only snapshots |
| `session-config` | client → core | 1.0 (implemented; v2) | `CREATE_SESSION_EX`, per-session worker config; v2 adds `GET_SESSION_CONFIG`/`SESSION_CONFIG` so clients read the resolved config |
| `inline-images` | core → client | 1.0 (implemented) | `EVENT` kind image: inline put/delete/move/frame/animate/virtual payloads |
| `session-metadata` | both | 1.1 (implemented) | `LIST_SESSION_META`/`SESSION_META_LIST`, `RENAME_SESSION`/`SESSION_RENAMED`; active-pane title, working directory and bounded preview. Feature version 2 appends a trailing `u64 core_generation` to `SESSION_META_LIST` so control clients can detect ids from a previous core epoch (session ids are per-epoch counters); a v1 payload carries none and v1 decoders reject trailing bytes, so the core gates the field on the negotiated feature version |
| `program-status` | both | 1.2 (implemented) | OSC 7501 `PANE_PROGRAM`/`SESSION_PROGRAM_LIST` full-state messages and aggregates |
| `session-delete` | both | 1.3 (implemented) | `DELETE_SESSION` force-removes a session and kills every pane process, regardless of controller/observer attachments. The requester receives `SESSION_CLOSED`; attached clients are detached and close. Picker recovery path for a wedged session; destructive and never reachable from terminal output |
| `shared-session` | both | 1.4 (implemented) | `ATTACH` modes 2 (input only) and 3 (interactive), multiple input-capable or resize-capable clients per session, per-client view, smallest-grid geometry (ADR 0021). Old clients keep modes 0/1 and the one-controller behavior |
| `core-handoff` | both | 1.4 (implemented) | `HANDOFF`, `HANDOFF_REQUEST`, `HANDOFF_STATE`, `HANDOFF_ACK`/`HANDOFF_ABORT`; worker `WORKER_QUIESCE`/`QUIESCED`/`ADOPT`/`ADOPTED`/`RESUME`/`PING`/`PONG` (ADRs 0020 and 0024). The v1 `HANDOFF_STATE` JSON blob is frozen; new fields, such as `worker_pids` added in 1.1.14, are optional and old/new cores tolerate their absence |
| `file-transfer` | both | 1.4 (implemented) | `FILE_PUT`/`FILE_GET`/`FILE_BEGIN`/`FILE_DATA`/`FILE_ACK` on a transfer-only attachment (ADR 0022) |
| `presentation-defaults` | core → client | planned | optional base palette/cursor/font-size defaults for clients with no local config |
| `agent-status` | core → client | reserved | unused placeholder from the 1.0 baseline; superseded by `program-status`, kept so the baseline event kind stays stable |
| `remote-attach` | client → core | future major/minor | authenticated remote handshake |

The baseline 1.0 message set is the tables below; it is not feature-gated. A
feature may add messages, not change baseline message layout.

### Unknown commands and forward compatibility

Feature negotiation is the primary mechanism. Ignoring unknown commands is only
a safety valve, because silently ignoring a request can leave the sender
waiting and can desynchronize state.

- An optional message for a feature that was not negotiated must **not** be
  sent. If one arrives:
  - request-like: reply `ERROR{code=unsupported_feature, request_id, ...}` and
    keep the connection usable where possible;
  - event-like: ignore it, count/log it, and continue. Events must not change
    state required to parse later frames.
- A message type that is not part of the negotiated baseline and is not tied to
  a negotiated feature is a protocol error: send `ERROR{code=unsupported_message}`
  and close the connection.
- Unknown fields inside a future extension block are skipped only when the block
  is length-prefixed and the negotiated baseline defines it as skippable.
- Malformed framing, impossible IDs, oversized lengths and invalid UTF-8 close
  the connection; they are never ignored as "unknown".

`ERROR` carries `code`, `message`, optional `request_id`, and optional
`retryable`. The connection survives a recoverable unsupported-feature error;
fatal framing errors close it.

### Core → worker

```text
WORKER_INIT {
  major: u16
  minor: u16
  features: [Feature]
  limits: Limits
  pane_id: u64
  config: SessionConfig     // shell, args, env, cwd, scrollback, term
  grid: {cols,rows}
  cell_px: {w,h}
  log_level: u8
}
```

Worker replies `WORKER_READY{pane_id, pid, major, minor, features}` or
`WORKER_FATAL{code, message}`. Core and worker ship together, but they use the
same handshake so a mixed old/new helper fails cleanly rather than misparsing.
Workers never load config files.

## 4. Identifiers and terminology

- **Session**: a persistent workspace with tabs and panes. `SessionID`.
- **Tab**: a split tree of panes. `TabID`.
- **Pane**: one PTY and one `vt.Screen`. `PaneID`.
- **Client**: one UI connection. `ClientID`.
- **Controller**: the resize-capable attachment used for the session grid and
  query baseline. With `shared-session` several interactive clients may attach;
  the smallest requested grid wins and input comes from every input-capable
  client. Without the feature, one controller and any number of observers.
- IDs are assigned by core, never reused within a core lifetime. A restarted
  core starts a new epoch; clients must not assume cross-core identity.

## 5. Session/topology messages

Client → core:

| Message | Fields | Notes |
|---|---|---|
| `LIST_SESSIONS` | — | returns summaries |
| `CREATE_SESSION` | name, initial grid/cell size | core starts one pane with server session config and attaches the caller as controller; replies `ATTACHED` |
| `CREATE_SESSION_EX` | name, grid/cell size, worker config | feature `session-config`: same as `CREATE_SESSION` with per-session executable/argv, environment, cwd and scrollback; empty fields inherit the core session config. Later tabs/splits reuse the resolved config. |
| `LIST_SESSION_PROGRAM` | — | feature `program-status`: OSC 7501 aggregate per session (most urgent state, kind, app, title, msg and counts per state). |
| `LIST_SESSION_META` | preview cols/rows | feature `session-metadata`: the baseline `SESSION_LIST` summary is frozen, so richer identification data uses its own request. Non-zero cols/rows also ask for a bounded preview of each session's active pane. |
| `RENAME_SESSION` | session_id, name | feature `session-metadata`: change a session's display name. Metadata only; panes, PTYs and terminal state are untouched. Accepted from the session's controller or while the session is free; a disconnected renamer briefly attaches as controller. |
| `DELETE_SESSION` | session_id | feature `session-delete`: force-destroys a session and every pane process, even when another client controls it. Unlike `CLOSE_TAB` it does not require the controller role. The core acks the requester with `SESSION_CLOSED` and broadcasts the same message to attached clients. |
| `GET_SESSION_CONFIG` | session_id | feature `session-config` v2: return the resolved worker config a new pane in the session would use. |
| `FILE_PUT` | request_id, session_id, path, mode, size, sha256 | feature `file-transfer`: upload; the core replies `FILE_ACK` and reads `FILE_DATA`. |
| `FILE_GET` | request_id, session_id, path | feature `file-transfer`: download; the core replies `FILE_BEGIN`, streams `FILE_DATA` and ends with `FILE_ACK{Done}`. |
| `FILE_ACK`, `FILE_DATA` | request_id, offset, ... | bidirectional transfer acks and chunks; one chunk in flight per direction. |

Relative transfer paths resolve against the session's trusted root: the
resolved session `dir` when set, otherwise the shell child's absolute cwd
(libproc/`/proc`), then OSC 7. OSC 7 is normalized at ingestion: a local
`file://` URI becomes a path, a plain absolute path stays, and anything else (a
remote-host URI, a relative value, another scheme) is metadata only and never
becomes a filesystem root.
The core resolves symlinks for the root and the target's parent, re-checks
containment, and opens the final component with `O_NOFOLLOW`. Transfer-only
attachments never enable the damage/snapshot stream.
| `ATTACH` | session_id, attach_mode, grid/cell size, query_baseline? | reply `ATTACHED` + snapshots |
| `DETACH` | — | closes this client's attachment; no PTY impact |
| `CREATE_TAB` | session_id | core creates a tab with one pane |
| `SPLIT_PANE` | pane_id, direction (right/down) | core starts a new pane |
| `CLOSE_PANE` | pane_id | destructive; closes PTY |
| `CLOSE_TAB` | tab_id | destructive |
| `MOVE_PANE` | pane_id, target_tab_id, direction/ratio | optional in M6.1 |
| `SET_RATIO` | node_id, ratio | core validates clamps |
| `SET_ACTIVE_PANE` | pane_id | per session hint; resize-capable clients. Shared clients keep their own view and send this only to update the preview hint |
| `SET_CONTROLLER` | client_id | core policy; explicit promotion |
| `SET_PANE_SIZE` | pane_id, cols, rows, cell_px | resize-capable only; core applies the smallest requested grid across attachments and orders VT then PTY resize |
| `PANE_INPUT` | pane_id, bytes | encoded key/mouse/paste bytes from client |
| `PANE_FOCUS` | pane_id, focused bool | reserved for wire compatibility; clients encode focus as input bytes (`CSI I`/`CSI O`) |
| `SET_QUERY_BASELINE` | colors, default cursor style/blink | resize-capable only; used only for terminal query replies |
| `PANE_SCROLL_REQUEST` | pane_id, first_doc_row, max_rows | for search/clipboard history; requires attachment to the pane's session |
| `POLICY_REPLY` | request_id, allowed, data? | clipboard/notification confirmation |
| `SHUTDOWN` | mode=all | explicit destructive shutdown; requires a resize-capable attachment |

Core → client:

| Message | Fields | Notes |
|---|---|---|
| `SESSION_LIST` | summaries | `Controllers` counts resize-capable attachments |
| `ATTACHED` | session_id, tabs, active_tab, pane IDs | then full snapshots |
| `TOPOLOGY` | session_id, tabs, active_tab | on change |
| `PANE_CHANGED` | pane_id, state running/exited/crashed, exit code | liveness |
| `PANE_FULL` | pane_id, snapshot block(s) | full state on attach/resync |
| `PANE_DAMAGE` | pane_id, rows, cursor/modes flags | damaged rows follow in `PANE_ROWS` |
| `PANE_ROWS` | pane_id, row blocks | chunked cell data |
| `PANE_STATE` | pane_id, cursor/modes/palette/cursor-style/title/cwd | deltas |
| `PANE_HISTORY` | pane_id, rows | response to scroll request |
| `EVENT` | pane_id, kind, payload | title/bell/notify/clipboard/OSC50/OSC22/image/cwd (program status uses `PANE_PROGRAM`) |
| `POLICY_REQUEST` | request_id, kind, payload | to the primary resize client; timeout enforced |
| `SESSION_CLOSED` | session_id, reason | client closes window or shows empty state; also the acknowledgement to a `DELETE_SESSION` requester |
| `SESSION_META_LIST` | entries (+ trailing `core_generation` u64 at `session-metadata` v2) | feature `session-metadata`: reply to `LIST_SESSION_META`; each entry carries the summary plus active pane id, sanitized title, display directory and optional preview. The trailing generation (omitted at v1) identifies the core epoch; a zero means unknown and the epoch guard is disabled |
| `SESSION_RENAMED` | session_id, name | feature `session-metadata`: broadcast to every client that negotiated the feature, so open pickers and listings update |
| `SESSION_PROGRAM_LIST` | entries | feature `program-status`: reply to `LIST_SESSION_PROGRAM`; each entry carries a session id, whether any record exists, the most urgent state/kind/app/title/msg and counts by state |
| `PANE_PROGRAM` | pane_id, seq, records | feature `program-status`: replaces a pane's complete OSC 7501 record set. `seq` is a monotonic per-pane core counter; a client ignores a state whose seq is older than the last one it applied, so attach replay cannot resurrect a cleared record. |
| `ERROR` | code, message, request_id? | protocol or command failure |
| `SESSION_CONFIG` | session_id, config | reply to `GET_SESSION_CONFIG` |
| `HANDOFF` | retry_after_ms, reason | feature `core-handoff`: the core is being replaced; reconnect and reattach |
| `HANDOFF_REQUEST`, `HANDOFF_STATE`, `HANDOFF_ACK`, `HANDOFF_ABORT` | version / state blob / reason | takeover connection, first frame before HELLO; listener and worker fds travel with `HANDOFF_STATE` via `SCM_RIGHTS` |

`CLOSE_PANE`, `CLOSE_TAB`, `SHUTDOWN` must never be reachable from a worker
event or terminal output. Only a client control message or local CLI can issue
them.

Handoff behavior (ADR 0020): after a valid `HANDOFF_REQUEST` the core stops
handling new commands, sends `HANDOFF` to attached clients, then quiesces the
workers. Command handling is serialized against this window: a message that
arrives while the handoff is in progress is processed only after the handoff
aborts (the connection closes on success). An aborted handoff clears the pause,
restores reads and restarts a reader whose old one already stopped, and sends
`WORKER_RESUME`. The new core bounds its whole adoption phase (state restore,
`WORKER_ADOPT` and the ack wait) below the old core's 10 s ACK deadline. If
adoption fails or the ACK cannot be written, it closes the adopted descriptors
without `WORKER_SHUTDOWN` and does not serve, so the old core can resume the
workers it still owns.

## 6. Pane snapshots

### Full snapshot

A `Tab { id, root, active_pane }` wraps one split tree. `root` is the
`TopologyNode` tree for that tab; `active_tab` selects the visible one. A
session always has at least one tab.

```text
PANE_FULL {
  pane_id: u64
  generation: u64          // increments on full/size change
  cols, rows: u16
  scrollback: u32          // retained rows
  scrollback_total: u64    // cumulative pushed rows; minus scrollback = evicted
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
receives a grid sized by the session's geometry policy (the smallest
resize-capable client under shared-session). Cell width in the grid is terminal
state; pixel metrics are hints for renderer layout and XTWINOPS.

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

A resize-capable client pushes `QueryBaseline` in `HELLO`/`ATTACH` and on theme
reload; with several, the newest wins. Core stores it for `OSC 4/10/11/12;?`
replies. On the last resize client detaching,
core keeps the last baseline (bounded) or falls back to canonical xterm. This
is the only presentation-derived value that affects terminal replies; it is
not rendering config.

### Session metadata and previews

The baseline `SessionSummary` (id, name, tab/pane counts, resize-client count) is
frozen and stays the attach decision input. Identifying *which* session is
which needs more, so the optional `session-metadata` feature adds it:

- The worker owns the active pane's title (OSC 0/2) and working directory.
  The directory is the shell child's actual cwd (libproc on macOS, `/proc` on
  Linux) when available, with OSC 7 as fallback; it is reported in `PANE_STATE`,
  `PANE_DAMAGE`, `PANE_FULL` and events. The core caches the last reported
  values only; it never parses terminal output.
- `LIST_SESSION_META` returns the cached values, sanitized (C0/C1/bidirectional
  controls stripped, bounded runes) and with an OSC 7 `file://` URI reduced to a
  display path. `RENAME_SESSION` changes only the session's display name.
- With non-zero preview dimensions the core asks each active pane's worker for
  a `WORKER_PREVIEW`: the visible grid sampled to at most 160x64 cells, bottom
  rows and left columns, with links and image references cleared. The listing
  waits a bounded time (250 ms) for replies; a slow or absent worker simply
  yields metadata without a preview.
- A preview is terminal state, not pixels. The client renders it with its own
  fonts, theme and palette. The core never stores a bitmap or scrollback
  contents, and the wire carries no rendering decisions.

A client that did not advertise `session-metadata` never receives
`SESSION_META_LIST` or `SESSION_RENAMED`, and sending the optional request
without the feature yields `ERROR{code=unsupported_feature}`.

### Program status (OSC 7501)

`vt` owns the bounded record set for each pane: parsing, validation,
parent/child clearing, `app` inheritance, the detection reply and lifetime rules
(RIS clears, DECSTR keeps, OSC 133 `A` and process exit drop `working`/
`blocked`). Workers send the changed record set, the core caches it per pane
for session listings and sends full-state messages only to clients that
negotiated the feature. The
aggregate listing picks the most urgent state (`blocked` > `error` > `working` >
`done` > `idle`) and reports the nearest message.

Program status deliberately travels as **full record state**, not per-report
events: `WORKER_PROGRAM` from the worker to the core and `PANE_PROGRAM` from the
core to clients. This keeps a report flood from becoming an event flood, and
the core-assigned per-pane `seq` makes attach replay and live updates commute.
The `EventProgramStatus` kind remains reserved in the 1.2 minor for wire
cleanliness but is not produced.

The unused `agent-status` event kind remains reserved in the 1.0 baseline for
wire stability; nothing produces it. `program-status` is the supported
contract. See [../reference/osc-7501-program-status.md](../reference/osc-7501-program-status.md)
and [../adr/0018-program-status-and-attention.md](../adr/0018-program-status-and-attention.md).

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
- `WORKER_QUERY_BASELINE{pane_id, baseline}` — the resize client's base colours,
  palette and cursor defaults for query replies; sent after `WORKER_INIT` and
  on `SET_QUERY_BASELINE`;
- `WORKER_PREVIEW_REQUEST{pane_id, request_id, cols, rows}`;
- `WORKER_SHUTDOWN`;
- `WORKER_QUIESCE`, `WORKER_ADOPT`, `WORKER_RESUME` for a graceful core handoff;
- `WORKER_PING` (liveness) and `WORKER_SET_SCROLLBACK` (config reload).

Worker sends:

- `WORKER_READY`;
- `WORKER_FULL` / `WORKER_DAMAGE` / `WORKER_ROWS` / `WORKER_STATE`;
- `WORKER_EVENT` (title, bell, notification, clipboard request, OSC 50/22,
  image, cwd, shell integration, program status);
- `WORKER_PREVIEW{pane_id, request_id, preview}` — a bounded sampled visible grid;
- `WORKER_PROGRAM{pane_id, records}` — the complete OSC 7501 record set after a change; full state, sent at most once per output frame, not per report;
- `WORKER_EXIT{status, signal}`;
- `WORKER_ERROR{code, message}`;
- `WORKER_QUIESCED`, `WORKER_ADOPTED`, `WORKER_PONG`.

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
- Policy requests have a timeout. No attached resize client → deny/cancel
  immediately for clipboard; ignore bell/notification; store title/cwd.

## 9. Resize, input and shared-session rules

- `PANE_INPUT` requires an input-capable attachment (modes 0, 2, 3). Several
  clients may type; bytes interleave between messages, never inside one.
- `SET_PANE_SIZE` requires a resize-capable attachment (modes 0, 3). The core
  applies the smallest grid requested by any resize-capable client for the
  pane, so a small window cannot clip; detaching a client recomputes it. Cell
  pixels are a hint from the most recent resize request. `cols` and `rows` must
  be within `1..1000` and `1..500`; the decoder and the core reject anything
  else before it can become the shared minimum.
- Topology changes (`CREATE_TAB`, `SPLIT_PANE`, `CLOSE_*`, `SET_RATIO`) and
  `SHUTDOWN` require resize capability. Observers and input-only clients can
  read, type and capture but not restructure.
- Active tab/pane is the client's own view under shared-session. The core keeps
  the last hint for previews/metadata; clients do not follow another client's
  view. Legacy clients keep the old core-driven behavior.
- Core orders resize as today: apply VT dimensions, then PTY winsize (raising
  SIGWINCH), then notify clients of the new grid/generation.
- Detached sessions keep their last grid. On attach, a resize-capable client may
  resize; read-only clients follow the session grid.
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
  client command against IDs it owns and the input/resize capabilities.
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
  stale socket, policy timeout, image replay, search history, session metadata
  and preview sampling.
- Two-client: controller/observer, two interactive shared clients, different
  sizes (smallest grid), different fonts/themes, query baseline,
  transfer-only attachments,
  promotion.
- Race detector on core, workers and client mirror.
- Performance: attach time, output MB/s, input latency, memory per pane,
  process count, frame coalescing under a slow client.

## 12. Sequence sketches

### Attach

```text
client: HELLO(major/minor, features, limits, grid, cell_px, query_baseline)
core:   HELLO_OK(sessions)
client: ATTACH(session, controller, size, query_baseline)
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
- Controller promotion policy is superseded by shared-session capabilities; a
  legacy `SET_CONTROLLER` remains for old clients.
- Live worker-code migration (PTY + full screen state) is deferred by ADR 0020;
  old workers finish their panes.
- `presentation-defaults` (core-provided palette/font-size fallback for a thin
  client) remains planned until a client consumes it.
- Protocol version 1 feature flags for remote/observer readiness.
