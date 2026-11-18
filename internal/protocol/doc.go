// Package protocol implements the TERM-IPC/1 wire format used by the headless
// core, UI clients and pane workers described in docs/design/CORE-PROTOCOL.md.
//
// It is the foundation of the M6 process split: version and feature
// negotiation, the length-prefixed frame codec, the HELLO/HELLO_OK handshake,
// the baseline session and multi-tab topology messages, the client-facing pane
// stream and the core/worker layer. It does not open sockets, spawn processes
// or drive a UI; those layers build on this package.
//
// # Baseline
//
// One wire frame is a little-endian u32 payload length (including the four-byte
// type header), one message-type byte, one flags byte, two reserved bytes and
// the payload. The length is capped at [MaxFrame]; frames above the cap, short
// lengths, non-zero reserved bits and invalid UTF-8 are protocol errors, never
// silently truncated. [Reader] and [Writer] enforce the same limits, and
// [DecodeMessage] rejects payloads with trailing bytes because baseline
// messages are fixed layouts.
//
// Version compatibility is major.minor: peers must share a major, the
// effective minor is the lower of the two, and optional behavior is gated by
// the intersection of named [Feature] entries. Unknown features are ignored.
// [Negotiate] implements that rule.
//
// # Sessions and multi-tab topology
//
// ATTACHED carries the session id, every [TabTopology] in display order, the
// active tab id and the flat pane id list. TOPOLOGY carries the same tab list
// and active tab after a change. Each tab carries a non-zero, unique TabID, its
// split tree, and an active pane that must belong to that tree (or be zero).
// The node budget ([MaxTopologyNodes]) is shared across all tabs in one
// message, so a tab list cannot multiply the tree bound; the tab count is
// bounded by [MaxTabs].
//
// SET_ACTIVE_TAB is a baseline client-to-core command (type 22) that selects
// the visible tab. The core owns active-tab state; the command carries only the
// tab id and rejects zero. SET_ACTIVE_PANE keeps its pane-scoped meaning.
//
// # Worker layer and pane encoding
//
// The core/worker message block is implemented here with numeric types 64..80:
// WORKER_INIT, WORKER_READY, WORKER_INPUT, WORKER_RESIZE,
// WORKER_SNAPSHOT_REQUEST, WORKER_HISTORY_REQUEST, WORKER_POLICY_REPLY,
// WORKER_SET_INTEREST, WORKER_SHUTDOWN, WORKER_FULL, WORKER_DAMAGE,
// WORKER_ROWS, WORKER_STATE, WORKER_EVENT, WORKER_EXIT, WORKER_ERROR and
// WORKER_FATAL. The block is disjoint from the client/core block (1..42) so one
// registry can describe both directions without renumbering.
//
// The pane encoding is presentation-neutral and shared by workers, the core
// and clients: [PaneState], [CellRow], [PaneSnapshot], [PaneDamage],
// [PaneHistory] and [PaneEvent]. A cell carries the rune, width marker,
// attributes, underline style, tagged foreground/background/underline colors,
// cluster and hyperlink ids and kitty image-placeholder fields. Cluster and
// hyperlink tables are bounded and ordered on the wire. A full snapshot must
// contain every visible row in one frame; history is paged. Encoders return
// [ErrFrameTooLarge] rather than truncating an over-large snapshot.
//
// # Client pane stream
//
// The core-to-client pane stream reuses the shared codecs:
//
//   - PANE_FULL ([PaneFull]) is a pane id plus a complete [PaneSnapshot].
//   - PANE_DAMAGE ([PaneDamageUpdate]) is a pane id plus a [PaneDamage]. The Go
//     wrapper is named PaneDamageUpdate only to avoid colliding with the
//     payload type; the wire type and name are PANE_DAMAGE.
//   - PANE_ROWS ([PaneRows]) is a pane id, a request id and a [PaneHistory] row
//     block. It is used for unsolicited or chunked rows.
//   - PANE_STATE ([PaneStateUpdate]) is a pane id, a generation and a
//     [PaneState]. It is named PaneStateUpdate only to avoid colliding with the
//     payload type; the wire type and name are PANE_STATE.
//   - PANE_HISTORY ([PaneHistoryReply]) is the reply to PANE_SCROLL_REQUEST and
//     has the same layout as PANE_ROWS (pane id, request id, [PaneHistory]). The
//     two names distinguish a requested scrollback page from unsolicited data
//     without inventing a second payload shape.
//   - EVENT ([Event]) is a pane id plus a [PaneEvent] for one terminal side
//     effect.
//   - POLICY_REQUEST ([PolicyRequest]) is a request id plus a [PaneEvent] whose
//     kind is a clipboard write or a desktop notification. The clipboard
//     event's embedded request id is derived from the outer id, so the two can
//     never disagree. The controller answers with POLICY_REPLY.
//
// Every encoder bounds the payload by [MaxFrame]. Every decoder rejects
// truncated payloads, trailing bytes, over-large counts and dangling cluster or
// hyperlink references through the shared bounded pane codecs.
//
// # Deferred layers
//
// The MOVE_PANE payload (type 11) remains deferred and returns
// [ErrUnsupportedPayload]. File transfer, the remote-attach handshake and
// observer-controller promotion are also deferred. Inline images are
// implemented as EventImage payloads, but replaying placements that existed
// before a client attached is deferred.
//
// # Wire choices
//
// The design document leaves a few details open; this package fixes them for
// the first version:
//
//   - A split ratio on the wire is a u16 in basis points (0..10000). The core
//     still validates and clamps it.
//   - QueryBaseline carries a full 256-entry base palette so OSC 4 queries for
//     any index can be answered from the controller baseline.
//   - An ERROR request id is always encoded as a u64 where 0 means "no request
//     id"; retryable is a one-byte boolean.
//   - A topology leaf is identified by a non-zero PaneID; a split node must
//     have a non-zero NodeID because SET_RATIO addresses it.
//   - A tab list is ordered by display position. Tab ids are non-zero and
//     unique; a non-zero active tab must be present. An active tab of zero means
//     no tab is selected, which is valid for a topology update.
//   - A SessionSummary carries the session id, name, tab count, pane count and
//     attached controller count.
//   - Session titles, directories, previews and renames travel in the
//     "session-metadata" feature; OSC 7501 records and aggregates travel in
//     "program-status". Baseline message layouts are unchanged.
//   - Baseline messages are not extensible: decoders reject trailing bytes.
//     Optional behavior is added with a new feature and a new message type.
//   - A color is a mode byte plus only the bytes that mode uses: none for
//     default, one palette index for indexed, three channel bytes for RGB.
//   - Application color overrides carry explicit set flags for the default
//     foreground, background and cursor. A default color is written only when
//     its set flag is true, and a palette entry only when its PaletteSet flag
//     is set, so an unset entry is absent rather than a made-up core theme
//     color. Unset values decode to the zero color. Cursor style and blink
//     likewise carry Has flags and are written only when set.
//   - A full snapshot is a single frame; it is not resumable in parts. A frame
//     that would exceed MaxFrame is a clear error, and a decoded full snapshot
//     must contain every visible row in index order.
//   - Row indices are visible rows for full/damage frames and zero-based page
//     positions for history frames; duplicates are rejected.
//   - Cluster and hyperlink tables are encoded in id order and a cell that
//     references an id missing from the frame's table is rejected.
//   - Every decoded count is bounded both by its own protocol cap and by the
//     bytes remaining in the payload, so a small frame cannot request a large
//     allocation.
package protocol
