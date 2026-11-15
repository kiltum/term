# 0008. Per-rune font fallback

- Status: accepted
- Date: 2026-11-15

## Context

The renderer used one face for every cell. A configured programming font such
as Fira Code does not cover Latin Extended, IPA, mathematical alphanumerics or
CJK, so those cells fell back to the face's `.notdef` box. Ghostty and other
terminals resolve each missing rune against a system font chain.

## Decision

`internal/fonts` resolves an ordered fallback chain at startup:

- `fallback-fonts` lists installed families tried first, in order. A family
  that cannot be resolved is a startup error, so a typo is visible.
- `font-fallback = true` (the default) appends a small platform chain:
  Menlo, STIX Two Math, Apple Symbols and Hiragino Sans on macOS;
  DejaVu Sans, Noto Sans, Liberation Sans and Noto Sans CJK SC elsewhere.
  Missing default files are skipped.

`internal/render` parses each fallback font at the renderer's pixel size.
For a cell it takes the first rune (the explicit rune, or the first rune of a
grapheme cluster) and uses the primary face when it has a real glyph; otherwise
it walks the fallback chain and caches the chosen face per rune. Zero glyph
index is treated as missing. Fallback glyphs are rasterised into the same
primary cell width and baseline, so the grid does not move.

## Consequences

- Text in a configured limited font shows the intended characters without
  changing the primary cell metrics.
- The chain is bounded and configurable; disabling it restores the previous
  tofu behavior.
- Font data for the default chain is read once at startup (about 12 MiB on
  macOS). Faces are cheap; parsing repeats per renderer/font size.
- The choice is per first rune, not per shaped run. A cluster whose base is
  covered but whose combining marks are not still uses the primary face. This
  is acceptable for a cell-grid terminal and keeps the mask cache keyed by
  text/cells.
- Color emoji are handled separately from the monochrome chain. The renderer
  calls an optional `ColorGlyph` callback for emoji-presentation clusters; on
  macOS a CoreText/CoreGraphics shim draws the shaped cluster into a cell-sized
  RGBA image, and `emoji-font` selects a color family. Rasterisation happens on
  a worker goroutine so even Noto Color Emoji's ~1 s first paint cannot freeze
  the window; the frame keeps a placeholder until the image arrives and is then
  invalidated. Linux still needs a color rasterizer (Noto Color Emoji is
  usually CBDT/COLR), but the renderer interface does not change.

## Alternatives considered

- **CoreText per-rune resolution:** closest to Ghostty, but Mac-only cgo in
  the render path and hard to test headlessly. The explicit chain covers the
  common gaps and stays pure Go.
- **One global fallback font:** simpler, but no single installed font covers
  Latin Extended, math and CJK well; a chain is required in practice.
- **Shaping/runs:** correct for complex clusters, but a much larger change
  (HarfBuzz/CoreText) than the cell-grid renderer needs today.
