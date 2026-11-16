# 0010. Opt-in ligatures through OpenType shaping

- Status: accepted
- Date: 2026-11-16

## Context

Programming fonts such as Fira Code and JetBrains Mono define contextual
substitutions and ligatures in their GSUB tables: `->`, `=>`, `!=`, `===`,
`www` and others draw as composed shapes. `internal/render` previously drew one
glyph per cell through `font.Face.Glyph(rune)`, so those substitutions never
applied. Many fonts express a ligature as several glyphs with individual
clusters (Fira Code uses spacer glyphs plus a wide final glyph) rather than one
glyph spanning several cells, so matching only rune pairs cannot reproduce them.

## Decision

`font-ligatures = true` enables shaping for **printable ASCII, primary-font,
style-uniform runs**. `internal/render` parses the same face with
`github.com/go-text/typesetting` and shapes complete runs, then rasterises the
resulting glyph IDs with `x/image/font/sfnt` outlines and `x/image/vector`.
A run is shaped once and cached by text; a run is only replaced when shaping
actually changed a glyph ID or joined characters, so ordinary text keeps the
existing per-cell glyph cache and rendering.

The shaped run is composited as one mask spanning its cells, after the row's
cell backgrounds. Glyph outlines may extend into neighbouring cells (Fira
Code's `===` glyph does), so per-cell clipping would cut the ligature.
Decorations for covered cells (underline, link underline, strike, overline) are
redrawn after the mask. Fallback glyphs, wide cells, grapheme clusters, bidi,
emoji and anything outside ASCII stay on the per-cell path; a run is split at
those cells.

The option is off by default. It adds `go-text/typesetting` to the application
dependency set (it is already an indirect dependency of Gio); `vt` remains
dependency-light.

## Consequences

- Fira Code/JetBrains Mono ligatures render correctly, including multi-glyph
  contextual forms, without changing the cell grid or cursor model.
- Shaping is cached by run text and bounded; masks are bounded by entry count.
  The first frame that shows a new run pays the shaping/rasterisation cost.
- Only ASCII runs ligate. Non-ASCII shaping, bidi, and per-script features are
  future work.
- Ligature drawing cannot be selected cell-by-cell: a selection or search
  highlight under a run colors the cells, and the shaped mask draws over them.
- The renderer now depends on the shaping stack's interpretation of OpenType;
  esctest2/vtdiff still verify the terminal cell model independently because
  shaped drawing never changes screen state.
