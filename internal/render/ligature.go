package render

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"unicode/utf8"

	"github.com/go-text/typesetting/di"
	tsfont "github.com/go-text/typesetting/font"
	tsot "github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/shaping"
	"golang.org/x/image/font"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"

	"github.com/kiltum/term/vt"
)

const (
	// maxLigatureRun bounds one shaped run. Programming ligatures are short;
	// splitting a very long line keeps shaping and the mask bounded.
	maxLigatureRun = 128
	// maxShapedRuns bounds the shaping cache. Entries are small; clearing the
	// whole cache is cheaper than maintaining a second LRU.
	maxShapedRuns = 4096
	// maxLigatureMasks bounds rasterised run masks; maxLigatureMaskBytes also
	// bounds their total size, since tall cells make each mask large.
	maxLigatureMasks     = 256
	maxLigatureMaskBytes = 16 << 20
)

// ligatureState owns the shaping stack and its caches. It exists only when
// Options.Ligatures was set.
type ligatureState struct {
	shaper  shaping.HarfbuzzShaper
	face    *tsfont.Face
	sfnt    *sfnt.Font
	buf     sfnt.Buffer
	shaped  map[string]shapedRun
	masks   map[string]*image.Alpha
	covered map[rune]bool

	// maskBytes is the total size of cached run masks; maskLimit bounds it.
	maskBytes int
	maskLimit int

	// Per-row scratch, reused across rows and frames.
	runCells []bool
	runStart []int
	runs     []ligatureRun
	runes    []rune
	pending  []pendingLigature
	decor    []ligatureDecoration
}

// ligatureGlyph is one shaped glyph at a fixed-point pen position relative to
// the start of its run.
type ligatureGlyph struct {
	gid    sfnt.GlyphIndex
	offset fixed.Point26_6
}

// shapedRun is the cached shaping result for one run of text. changed is set
// when shaping substituted at least one glyph or joined characters, so an
// ordinary run keeps using the per-cell glyph cache.
type shapedRun struct {
	glyphs  []ligatureGlyph
	changed bool
	// xScale maps the shaped glyphs horizontally onto the terminal cell grid:
	// the hinted face rounds cellW to whole pixels (for example 17 px while
	// HarfBuzz's unhinted advance is 17.23 px), so without this scale long
	// runs drift into the next cell or run.
	xScale float64
}

// ligatureRun is one run of cells that shaping replaced. mask spans cells
// cells starting at cell start.
type ligatureRun struct {
	start int
	cells int
	text  string
	mask  *image.Alpha
}

// pendingLigature is a run mask waiting to be composited after the row's cell
// backgrounds are in place.
type pendingLigature struct {
	rect  image.Rectangle
	mask  *image.Alpha
	fg    color.NRGBA
	alpha uint8
	bold  bool
}

// ligatureDecoration is a cell decoration deferred until after the run mask is
// drawn, so the mask cannot cover an underline or strike-through.
type ligatureDecoration struct {
	rect           image.Rectangle
	fg             color.NRGBA
	underline      vt.UnderlineStyle
	underlineColor color.NRGBA
	hasUnderline   bool
	link           bool
	strike         bool
	overline       bool
}

// parseLigatureFont parses the same face with the shaping stack and the
// x/image outline reader. Shaping supplies glyph IDs; sfnt supplies their
// outlines for rasterisation.
func parseLigatureFont(data []byte, index int) (*tsfont.Face, *sfnt.Font, error) {
	if index < 0 {
		return nil, nil, fmt.Errorf("render: ligature font index %d is negative", index)
	}
	loaders, err := tsot.NewLoaders(bytes.NewReader(data))
	if err != nil {
		return nil, nil, fmt.Errorf("render: shape font data: %w", err)
	}
	if index >= len(loaders) {
		return nil, nil, fmt.Errorf("render: ligature font index %d out of range (%d face(s))", index, len(loaders))
	}
	f, err := tsfont.NewFont(loaders[index])
	if err != nil {
		return nil, nil, fmt.Errorf("render: shape font face %d: %w", index, err)
	}
	coll, err := sfnt.ParseCollection(data)
	if err != nil {
		return nil, nil, fmt.Errorf("render: outline font data: %w", err)
	}
	sf, err := coll.Font(index)
	if err != nil {
		return nil, nil, fmt.Errorf("render: outline font face %d: %w", index, err)
	}
	return tsfont.NewFace(f), sf, nil
}

// ligatureCell reports whether a cell can participate in a shaped run.
// Restricting runs to printable ASCII keeps bidi, fallback, emoji and grapheme
// clusters on the existing per-cell path.
func (r *Renderer) ligatureCell(c vt.Cell) bool {
	if c.Width != 1 || c.Cluster != 0 || c.Rune <= 0x20 || c.Rune >= 0x7f {
		return false
	}
	if c.Attr&vt.AttrConceal != 0 {
		return false
	}
	// Styled runs use their own faces; shaping them through the regular face
	// would lose the style, so they stay on the per-cell path.
	if c.Attr&(vt.AttrBold|vt.AttrItalic) != 0 {
		return false
	}
	return r.primaryCovers(c.Rune)
}

// primaryCovers reports whether the primary face can render r, caching the
// answer. Runs containing a fallback glyph are split so the fallback path keeps
// its existing metrics.
func (r *Renderer) primaryCovers(ch rune) bool {
	if ok, found := r.lig.covered[ch]; found {
		return ok
	}
	_, ok := r.face.GlyphAdvance(ch)
	r.lig.covered[ch] = ok
	return ok
}

// buildRowLigatures shapes style-uniform ASCII runs in one row and records
// which cells a shaped mask replaces.
func (r *Renderer) buildRowLigatures(cells []vt.Cell, cols, cursorX int) {
	lig := r.lig
	if cap(lig.runCells) < cols {
		lig.runCells = make([]bool, cols)
		lig.runStart = make([]int, cols)
	} else {
		lig.runCells = lig.runCells[:cols]
		lig.runStart = lig.runStart[:cols]
	}
	clear(lig.runCells)
	for i := range lig.runStart {
		lig.runStart[i] = -1
	}
	lig.runs = lig.runs[:0]

	x := 0
	for x < cols && x < len(cells) {
		// The cursor cell is drawn as a normal glyph so a block cursor never
		// sits under a different-sized ligature glyph.
		if x == cursorX || !r.ligatureCell(cells[x]) {
			x++
			continue
		}
		start := x
		first := cells[x]
		runes := lig.runes[:0]
		for x < cols && x < len(cells) && x-start < maxLigatureRun {
			if x == cursorX {
				break
			}
			c := cells[x]
			if !r.ligatureCell(c) || c.FG != first.FG || c.BG != first.BG ||
				c.Attr != first.Attr || c.UL != first.UL || c.Link != first.Link {
				break
			}
			runes = append(runes, c.Rune)
			x++
		}
		lig.runes = runes
		if len(runes) < 2 {
			continue
		}
		text := string(runes)
		sr := r.shapeRun(text)
		if !sr.changed {
			continue
		}
		mask := r.ligatureMask(text, sr)
		if mask == nil {
			continue
		}
		idx := len(lig.runs)
		lig.runs = append(lig.runs, ligatureRun{
			start: start,
			cells: len(runes),
			text:  text,
			mask:  mask,
		})
		lig.runStart[start] = idx
		for i := start; i < start+len(runes) && i < cols; i++ {
			lig.runCells[i] = true
		}
	}
}

// shapeRun shapes a run of ASCII text and reports whether the font substituted
// anything. Results are cached by text.
func (r *Renderer) shapeRun(text string) shapedRun {
	lig := r.lig
	if sr, ok := lig.shaped[text]; ok {
		return sr
	}
	runes := []rune(text)
	out := lig.shaper.Shape(shaping.Input{
		Text:      runes,
		RunStart:  0,
		RunEnd:    len(runes),
		Direction: di.DirectionLTR,
		Face:      lig.face,
		Size:      fixed.I(r.fontPx),
		Script:    language.Latin,
	})

	if len(lig.shaped) >= maxShapedRuns {
		clear(lig.shaped)
	}
	glyphs := make([]ligatureGlyph, 0, len(out.Glyphs))
	pen := fixed.Int26_6(0)
	changed := len(out.Glyphs) != len(runes)
	for _, g := range out.Glyphs {
		glyphs = append(glyphs, ligatureGlyph{
			gid:    sfnt.GlyphIndex(g.GlyphID),
			offset: fixed.Point26_6{X: pen + g.XOffset, Y: g.YOffset},
		})
		pen += g.Advance
		idx := g.TextIndex()
		if g.RunesCount() != 1 || g.GlyphsCount() != 1 ||
			idx < 0 || idx >= len(runes) {
			changed = true
			continue
		}
		want, err := lig.sfnt.GlyphIndex(&lig.buf, runes[idx])
		if err != nil || want != sfnt.GlyphIndex(g.GlyphID) {
			changed = true
		}
	}
	if !changed {
		glyphs = nil
	}
	sr := shapedRun{glyphs: glyphs, changed: changed}
	if changed && pen > 0 {
		cells := len(runes)
		sr.xScale = float64(cells*r.cellW*64) / float64(pen)
		for i := range glyphs {
			glyphs[i].offset.X = fixed.Int26_6(math.Round(float64(glyphs[i].offset.X) * sr.xScale))
		}
	}
	lig.shaped[text] = sr
	return sr
}

// ligatureMask rasterises every glyph of a shaped run into one mask spanning
// the run's cells. Glyph outlines may extend into neighbouring cells (Fira
// Code's composed forms do), so clipping per cell would cut the ligature. The
// glyphs are scaled to the cell grid in shapeRun; the mask is still widened
// when the final glyph's ink crosses the run's cell span, otherwise the last
// character of a run (a filename, for example) loses its right edge.
func (r *Renderer) ligatureMask(text string, sr shapedRun) *image.Alpha {
	lig := r.lig
	if mask, ok := lig.masks[text]; ok {
		return mask
	}
	cells := utf8.RuneCountInString(text)
	if cells < 1 {
		return nil
	}
	w := cells * r.cellW
	if w < 1 {
		w = 1
	}
	ppem := fixed.I(r.fontPx)
	// The hinted face rounds cellW to whole pixels (for example 17 px while
	// HarfBuzz's unhinted advance is 17.23 px). Scale the whole shaped run
	// horizontally to the terminal grid so glyphs cannot drift into the next
	// cell or the following run.
	xScale := sr.xScale
	if xScale <= 0 {
		xScale = 1
	}
	if overhang := ligatureInkWidth(lig, r.fontPx, sr, xScale); overhang > w {
		if limit := cells*r.cellW + 2*r.cellW; overhang < limit {
			w = overhang
		} else {
			w = limit
		}
	}
	mask := image.NewAlpha(image.Rect(0, 0, w, r.cellH))
	var rast vector.Rasterizer
	dotY := fixed.I(r.ascent)
	for _, g := range sr.glyphs {
		segments, err := lig.sfnt.LoadGlyph(&lig.buf, g.gid, ppem, nil)
		if err != nil {
			continue
		}
		rast.Reset(w, r.cellH)
		rast.DrawOp = draw.Over
		dotX := g.offset.X
		dotYg := dotY + g.offset.Y
		x := func(v fixed.Int26_6) float32 {
			return float32(float64(v)*xScale/64 + float64(dotX)/64)
		}
		y := func(v fixed.Int26_6) float32 {
			return float32(float64(v+dotYg) / 64)
		}
		for _, seg := range segments {
			switch seg.Op {
			case sfnt.SegmentOpMoveTo:
				rast.MoveTo(x(seg.Args[0].X), y(seg.Args[0].Y))
			case sfnt.SegmentOpLineTo:
				rast.LineTo(x(seg.Args[0].X), y(seg.Args[0].Y))
			case sfnt.SegmentOpQuadTo:
				rast.QuadTo(
					x(seg.Args[0].X), y(seg.Args[0].Y),
					x(seg.Args[1].X), y(seg.Args[1].Y),
				)
			case sfnt.SegmentOpCubeTo:
				rast.CubeTo(
					x(seg.Args[0].X), y(seg.Args[0].Y),
					x(seg.Args[1].X), y(seg.Args[1].Y),
					x(seg.Args[2].X), y(seg.Args[2].Y),
				)
			}
		}
		rast.Draw(mask, mask.Bounds(), image.Opaque, image.Point{})
	}

	ink := false
	for _, a := range mask.Pix {
		if a != 0 {
			ink = true
			break
		}
	}
	if !ink {
		return nil
	}
	size := len(mask.Pix)
	limit := lig.maskLimit
	if limit <= 0 {
		limit = maxLigatureMaskBytes
	}
	if size <= limit {
		for len(lig.masks) > 0 && (len(lig.masks) >= maxLigatureMasks || lig.maskBytes+size > limit) {
			for old, oldMask := range lig.masks {
				lig.maskBytes -= len(oldMask.Pix)
				delete(lig.masks, old)
				break
			}
		}
		lig.masks[text] = mask
		lig.maskBytes += size
	}
	return mask
}

// ligatureInkWidth returns the rightmost ink column of a shaped run in the
// run's fixed-point coordinates, rounded up to whole pixels. It is used to
// widen a run mask when the shaped advances overrun the cell grid.
func ligatureInkWidth(lig *ligatureState, fontPx int, sr shapedRun, xScale float64) int {
	ppem := fixed.I(fontPx)
	maxInk := fixed.Int26_6(0)
	for _, g := range sr.glyphs {
		bounds, _, err := lig.sfnt.GlyphBounds(&lig.buf, g.gid, ppem, font.HintingNone)
		if err != nil {
			continue
		}
		scaledMax := fixed.Int26_6(math.Round(float64(bounds.Max.X) * xScale))
		if x := g.offset.X + scaledMax; x > maxInk {
			maxInk = x
		}
	}
	return maxInk.Ceil()
}
