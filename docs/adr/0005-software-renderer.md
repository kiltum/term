# 0005. Software frame renderer with Gio presentation

- Status: accepted
- Date: 2026-11-15

## Context

ADR 0002 chose Gio for windowing and presentation. Gio v0.10's text API is a
glyph iterator with its own shaping and caching model, while a terminal needs a
fixed cell grid, explicit attributes, deterministic damage repaints, and
headless testability.

## Decision

`internal/render` is a software renderer. It draws the grid into an
`image.RGBA` using Go Mono (`golang.org/x/image/font/opentype`) with a bounded
per-glyph mask cache. `internal/ui` owns the Gio window, event loop and presents
the image with a single `paint.ImageOp`.

## Consequences

- Rendering is headless-testable with pixel assertions and independent of
  Gio's text API.
- Full control over cell layout, wide cells, attributes and cursor styles.
- Each frame uploads one window-sized RGBA texture. Frames occur only on
  session damage, so idle cost is zero. If upload becomes a bottleneck, the
  next step is damage-rectangle texture updates or a GPU glyph atlas; the
  `internal/render` API stays the same.
- No shaping, font fallback or ligatures in M2; Go Mono is used for
  everything. M4 introduces fallback and shaping.
- The image is rendered in device pixels, so Retina output is crisp without
  extra scaling.

## Alternatives considered

- **Gio's text shaper per row:** handles shaping and fallback, but variable
  width layout and per-cell positioning fight the terminal grid.
- **GPU glyph atlas immediately:** best performance, but much more M2 code and
  untestable without a window.
