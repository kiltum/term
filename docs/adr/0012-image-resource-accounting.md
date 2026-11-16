# 0012. Image resource accounting

- Status: accepted
- Date: 2026-11-16

## Context

Inline images are attacker-controlled. A byte cap alone does not bound the
resources an image sequence can consume: millions of tiny animation frames
stay under a payload-only cap while their bookkeeping grows, a `U=1`
placeholder can request a huge display span from a tiny source, decoded
animation roots can outlive their placements, a scaled-image cache can retain
images that left the view, and a translucent placement can be composited
repeatedly into rows that were already final.

## Decision

- **Budget units.** The kitty store charges each stored image its payload plus
  a fixed 64-byte per-image and 64-byte per-frame overhead. The store is capped
  at 64 MiB, 64 images and 1024 frames per image; a rejected transmit does not
  leave an image number mapped. Per image, the core still enforces 32 MiB,
  16 Mi pixels, 16384 pixels per side and a 1000x500-cell cursor span. The UI
  keeps at most 32 decoded placements, a 64 Mi-pixel decoded budget, and per
  animation at most 512 frames and 64 MiB of compressed frame data. The
  renderer's scaled-image cache holds at most 64 entries and 64 MiB.
- **Virtual placements.** A `U=1` placement clamps its display cell span to the
  inline-image per-side and area pixel caps before the event is emitted. The
  renderer bounds a full virtual canvas at 4 Mi pixels: smaller canvases use the
  shared scaled-image cache, while a larger one is drawn one cell at a time
  from its source sub-rectangle through a reusable cell-sized scratch buffer.
- **Animation lifetime.** Decoded animation roots are pruned when no placement
  references the image id. Frames for an unplaced image are kept compressed and
  are neither decoded nor ticked until a placement displays them. The core
  re-sends the root when the image is placed again.
- **Compositing.** Images are composited only onto the horizontal bands that
  intersect rows repainted in the current frame. A row that is already final is
  never blended again, so a translucent placement cannot accumulate alpha
  across cursor blinks or unrelated damaged-row frames.

## Consequences

- A hostile stream is bounded by bytes, pixel area, entry counts and per-frame
  work at every layer, not only by the wire size of one sequence.
- A large virtual canvas still renders correctly, at the cost of per-cell
  scaling work instead of one cached full-canvas copy.
- Animation frames for off-screen images cost compressed storage but no decoded
  pixels or timer work, and an evicted placement releases its decoded root.
- Damaged-row frames keep image pixels stable; the renderer must still redraw
  the bands belonging to rows it repaints.

## Alternatives considered

- **Payload-only byte cap:** simple, but tiny frames and bookkeeping turn it
  into unbounded memory. Rejected.
- **Decode every animation frame eagerly:** makes playback cheap but lets an
  unplaced image pin large decoded buffers. Rejected.
- **Cache every virtual canvas at full size:** fast for normal images, but a
  hostile span forces a multi-hundred-megabyte allocation. Rejected in favor
  of the per-cell source-slice path above the cap.
- **Composite all image rows every frame:** hides partial-repaint holes but
  re-blends translucent pixels indefinitely. Rejected; only painted bands are
  composited.
