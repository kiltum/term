# 0007. Snapshot rendering and off-frame search

- Status: accepted
- Date: 2026-11-15

## Context

`vt.Screen` is mutated by the parser goroutine and read by the frame loop under
one mutex. M2 drew the whole frame while holding that mutex. Inline images make
this untenable: scaling a 16 Mi-pixel placement, rasterising glyphs and
rebuilding search buckets can take milliseconds, during which the parser cannot
run. PTY output backs up, the child blocks on write, and keypress latency
leaves the performance budget. Searching a 10k-line scrollback under the same
lock has the same problem.

## Decision

The UI copies only the window it is about to draw into a `vt.RenderSnapshot`
under the session lock, releases the lock, and draws the snapshot. A snapshot
owns its cell copies and the cluster text those cells reference; palette,
cursor and mode values are value copies. `internal/render` accepts either a
live `vt.Screen` or a snapshot through a small read-only interface, so the
headless renderer tests keep using a screen directly.

Scrollback search follows the same idea: a background goroutine copies the
retained document into a snapshot under a short lock, runs
`internal/search.Find` over the copy, and delivers the result to the frame loop
through a channel. A result whose query is no longer current is discarded.

## Consequences

- Parser progress no longer depends on frame cost. A slow frame delays
  presentation, not the child process.
- The copy costs one pass over the visible rows per frame plus one allocation
  of row storage that is reused; cluster text is copied by reference.
- Snapshot rows freeze at capture time. Output arriving during the draw is
  handled by the normal damage wakeup on the next frame.
- A full-document search snapshot costs one copy of the scrollback. The UI
  copies at most the newest 20,000 rows; that is a bounded, user-initiated cost
  and it happens off the frame goroutine.
- The renderer's source is an interface, not `*vt.Screen`; a future multi-pane
  layout can snapshot several panes in the same pass.

## Alternatives considered

- **Keep drawing under the lock:** simplest, but leaves the image-scaling and
  glyph-cache stalls the review identified.
- **Copy the whole screen every frame:** unnecessary; only the visible window
  is read.
- **Lock-free ring buffers for every screen field:** a much larger core change
  with a harder consistency story than one copy under the existing mutex.
