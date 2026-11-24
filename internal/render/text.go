package render

import (
	"image"
	"image/color"
	"image/draw"

	"github.com/kiltum/term/internal/selection"
	"github.com/kiltum/term/vt"
)

// rowDraw carries the per-frame state a single row's cells need. It keeps the
// row loop in Draw and the cell, attribute and decoration work here.
type rowDraw struct {
	s            ScreenSource
	cols         int
	screenRows   int
	scrollback   int
	offset       int
	bounds       image.Rectangle
	bgDefault    color.NRGBA
	bgDef        vt.Color
	fgDef        vt.Color
	reverse      bool
	transparent  bool
	virtualExact map[VirtualKey]*VirtualImage
	virtualAny   map[uint32]*VirtualImage
	sel          selection.Range
	hasSel       bool
	selAccent    color.NRGBA
	searchHits   map[int][]selection.Range
	currentHits  map[int][]selection.Range
	cursorRow    int
	cursorX      int
	hasCursor    bool
}

// drawRow draws one viewport row: its cell backgrounds, glyphs, attributes,
// decorations and virtual placeholder slices.
func (r *Renderer) drawRow(y int, st *rowDraw) {
	y0 := y * r.cellH
	rowBG := st.bgDefault
	if st.transparent {
		rowBG = color.NRGBA{}
	}
	fillRect(r.img, image.Rect(0, y0, st.bounds.Dx(), y0+r.cellH), rowBG)
	if y >= st.screenRows {
		return
	}

	index := st.scrollback - st.offset + y
	var cells []vt.Cell
	switch {
	case index < st.scrollback && index >= 0:
		cells = st.s.ScrollbackRow(index)
	default:
		screenRow := index - st.scrollback
		if screenRow >= 0 && screenRow < st.screenRows {
			cells = st.s.Row(screenRow)
		}
	}
	if cells == nil {
		return
	}
	cursorX := -1
	if st.hasCursor && y == st.cursorRow {
		cursorX = st.cursorX
	}
	if r.lig != nil {
		r.buildRowLigatures(cells, st.cols, cursorX)
	}
	var pending []pendingLigature
	var decor []ligatureDecoration
	if r.lig != nil {
		pending = r.lig.pending[:0]
		decor = r.lig.decor[:0]
	}

	for x := 0; x < st.cols && x < len(cells); {
		c := cells[x]
		if c.Width == 0 {
			// Orphan continuation without a lead cell; skip it and keep drawing
			// the rest of the row.
			x++
			continue
		}
		w := int(c.Width)
		if w < 1 {
			w = 1
		}
		if x+w > st.cols {
			w = st.cols - x
		}
		covered := false
		runStart := -1
		if r.lig != nil {
			if x < len(r.lig.runCells) {
				covered = r.lig.runCells[x]
			}
			if x < len(r.lig.runStart) {
				runStart = r.lig.runStart[x]
			}
		}

		fg := resolve(st.s, c.FG, st.fgDef)
		cellBG := resolve(st.s, c.BG, st.bgDef)
		if c.Attr&vt.AttrBold != 0 && c.FG.Mode == vt.ColorIndexed && c.FG.Index() < 8 {
			fg = resolve(st.s, vt.IndexedColor(c.FG.Index()+8), st.fgDef)
		}
		if (c.Attr&vt.AttrReverse != 0) != st.reverse {
			fg, cellBG = cellBG, fg
		}
		selected := st.hasSel && rangeContainsCell(st.sel, index, x, w)
		current := rangesContainCell(st.currentHits[index], index, x, w)
		search := !current && rangesContainCell(st.searchHits[index], index, x, w)

		rect := image.Rect(x*r.cellW, y0, (x+w)*r.cellW, y0+r.cellH)
		if st.transparent && cellBG == st.bgDefault {
			// The window background image shows through a default cell. Tint
			// it for selection/search instead of covering it with the theme
			// background.
			if selected {
				blendRect(r.img, rect, st.selAccent, selectionAlpha)
			}
			// The focused match wins over ordinary matches and is drawn after
			// the selection blend, so it stays visible inside a selection.
			if current {
				blendRect(r.img, rect, searchCurrentAccent, searchCurrentAlpha)
			} else if search {
				blendRect(r.img, rect, searchAccent, searchAlpha)
			}
		} else {
			if selected {
				cellBG = blendColorAlpha(cellBG, st.selAccent, selectionAlpha)
			}
			if current {
				cellBG = blendColorAlpha(cellBG, searchCurrentAccent, searchCurrentAlpha)
			} else if search {
				cellBG = blendColorAlpha(cellBG, searchAccent, searchAlpha)
			}
			fillRect(r.img, rect, cellBG)
		}

		var text string
		var ch rune
		if c.Cluster != 0 {
			text = st.s.CellText(c)
		} else if c.Rune != 0 && c.Rune != ' ' {
			ch = c.Rune
		}
		if c.Attr&vt.AttrConceal != 0 {
			text = ""
			ch = 0
		}
		if text != "" || ch != 0 {
			alpha := uint8(255)
			if c.Attr&vt.AttrFaint != 0 {
				alpha = 140
			}
			bold := c.Attr&vt.AttrBold != 0
			italic := c.Attr&vt.AttrItalic != 0
			if covered {
				if runStart >= 0 && r.lig != nil {
					run := r.lig.runs[runStart]
					pending = append(pending, pendingLigature{
						rect:  image.Rect(run.start*r.cellW, y0, run.start*r.cellW+run.mask.Bounds().Dx(), y0+r.cellH),
						mask:  run.mask,
						fg:    fg,
						alpha: alpha,
						bold:  bold,
					})
				}
			} else if !r.drawColorGlyph(ch, text, w, rect) {
				r.drawGlyph(ch, text, w, rect, fg, alpha, bold, italic)
			}
		}

		if r.lig != nil && covered {
			if c.Attr&vt.AttrUnderline != 0 || c.Link != 0 ||
				c.Attr&vt.AttrStrike != 0 || c.Attr&vt.AttrOverline != 0 {
				ul := fg
				if c.UL.Mode != vt.ColorDefault {
					ul = resolve(st.s, c.UL, st.fgDef)
				}
				decor = append(decor, ligatureDecoration{
					rect:           rect,
					fg:             fg,
					underline:      c.Underline,
					underlineColor: ul,
					hasUnderline:   c.Attr&vt.AttrUnderline != 0,
					link:           c.Link != 0,
					strike:         c.Attr&vt.AttrStrike != 0,
					overline:       c.Attr&vt.AttrOverline != 0,
				})
			}
		} else {
			if c.Attr&vt.AttrUnderline != 0 {
				ul := fg
				if c.UL.Mode != vt.ColorDefault {
					ul = resolve(st.s, c.UL, st.fgDef)
				}
				drawUnderline(r.img, rect, ul, c.Underline)
			} else if c.Link != 0 {
				// OSC 8 links carry no attribute bit; underline them so display
				// text cannot visually masquerade as a plain cell.
				drawUnderline(r.img, rect, fg, vt.UnderlineSingle)
			}
			if c.Attr&vt.AttrStrike != 0 {
				ym := rect.Min.Y + r.cellH/2
				fillRect(r.img, image.Rect(rect.Min.X, ym, rect.Max.X, ym+1), fg)
			}
			if c.Attr&vt.AttrOverline != 0 {
				fillRect(r.img, image.Rect(rect.Min.X, rect.Min.Y, rect.Max.X, rect.Min.Y+1), fg)
			}
		}
		if c.Image != 0 && st.virtualExact != nil {
			v := st.virtualExact[VirtualKey{ID: c.Image, PlacementID: c.Placement}]
			if v == nil && c.Placement == 0 {
				v = st.virtualAny[c.Image]
			}
			if v != nil {
				r.drawVirtualCell(*v, c.ImageRow, c.ImageCol, rect)
			}
		}

		x += w
	}
	for _, pl := range pending {
		drawFG := pl.fg
		if pl.alpha < 255 {
			drawFG.A = uint8(uint16(drawFG.A) * uint16(pl.alpha) / 255)
		}
		src := r.uniform(drawFG)
		draw.DrawMask(r.img, pl.rect, src, image.Point{}, pl.mask, image.Point{}, draw.Over)
		if pl.bold {
			boldRect := image.Rect(pl.rect.Min.X+1, pl.rect.Min.Y, pl.rect.Max.X+1, pl.rect.Max.Y)
			draw.DrawMask(r.img, boldRect, src, image.Point{}, pl.mask, image.Point{}, draw.Over)
		}
	}
	for _, d := range decor {
		if d.hasUnderline {
			drawUnderline(r.img, d.rect, d.underlineColor, d.underline)
		} else if d.link {
			drawUnderline(r.img, d.rect, d.fg, vt.UnderlineSingle)
		}
		if d.strike {
			ym := d.rect.Min.Y + r.cellH/2
			fillRect(r.img, image.Rect(d.rect.Min.X, ym, d.rect.Max.X, ym+1), d.fg)
		}
		if d.overline {
			fillRect(r.img, image.Rect(d.rect.Min.X, d.rect.Min.Y, d.rect.Max.X, d.rect.Min.Y+1), d.fg)
		}
	}
	if r.lig != nil {
		r.lig.pending = pending
		r.lig.decor = decor
	}
}

func drawUnderline(dst *image.RGBA, rect image.Rectangle, c color.NRGBA, style vt.UnderlineStyle) {
	if rect.Empty() {
		return
	}
	h := rect.Dy() / 12
	if h < 1 {
		h = 1
	}
	if h > 3 {
		h = 3
	}
	y := rect.Max.Y - h - 1
	if y < rect.Min.Y {
		y = rect.Min.Y
	}
	switch style {
	case vt.UnderlineNone:
		// AttrUnderline is cleared for this style; nothing to draw.
	case vt.UnderlineSingle:
		fillRect(dst, image.Rect(rect.Min.X, y, rect.Max.X, y+h), c)
	case vt.UnderlineDouble:
		// Two solid rows with a one-row gap between them.
		if top := y - h - 1; top >= rect.Min.Y {
			fillRect(dst, image.Rect(rect.Min.X, top, rect.Max.X, top+h), c)
		}
		fillRect(dst, image.Rect(rect.Min.X, y, rect.Max.X, y+h), c)
	case vt.UnderlineCurly:
		drawCurlyUnderline(dst, rect, c, h, y)
	case vt.UnderlineDotted:
		drawDashedUnderline(dst, rect, c, h, y, max(1, h), max(3, h*4))
	case vt.UnderlineDashed:
		dash := max(2, h*3)
		drawDashedUnderline(dst, rect, c, h, y, dash, dash+max(1, h))
	}
}

// drawCurlyUnderline draws a triangle-wave zigzag scaled to the cell height.
// Each column gets a vertical segment so the wave stays visible at small font
// sizes.
func drawCurlyUnderline(dst *image.RGBA, rect image.Rectangle, c color.NRGBA, h, y int) {
	amp := min(h+1, max(1, rect.Dy()/8))
	if amp < 1 {
		amp = 1
	}
	period := 4 * amp
	if period < 4 {
		period = 4
	}
	mid := period / 2
	for x := rect.Min.X; x < rect.Max.X; x++ {
		phase := (x - rect.Min.X) % period
		var dy int
		if phase < mid {
			dy = -(phase * amp) / mid
		} else {
			dy = -((period - phase) * amp) / mid
		}
		top := y + dy
		if top < rect.Min.Y {
			top = rect.Min.Y
		}
		if top+h > rect.Max.Y {
			top = rect.Max.Y - h
		}
		fillRect(dst, image.Rect(x, top, x+1, top+h), c)
	}
}

// drawDashedUnderline draws dashes of dashWidth pixels separated so that the
// cycle is stride pixels. Dotted underlines use the same primitive with a
// shorter dash, which keeps both patterns distinguishable at every size.
func drawDashedUnderline(dst *image.RGBA, rect image.Rectangle, c color.NRGBA, h, y, dashWidth, stride int) {
	if dashWidth < 1 {
		dashWidth = 1
	}
	if stride <= dashWidth {
		stride = dashWidth + 1
	}
	for x := rect.Min.X; x < rect.Max.X; x += stride {
		end := x + dashWidth
		if end > rect.Max.X {
			end = rect.Max.X
		}
		fillRect(dst, image.Rect(x, y, end, y+h), c)
	}
}
