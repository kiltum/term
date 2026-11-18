package render

import (
	"image"
	"image/color"

	"github.com/kiltum/term/vt"
)

func (r *Renderer) drawCursor(s ScreenSource, def vt.Color, bg color.NRGBA, transparent bool, hollow bool) {
	cur := s.Cursor()
	cols, rows := s.Size()
	if !cur.Visible || cur.X < 0 || cur.X >= cols || cur.Y < 0 || cur.Y >= rows {
		return
	}
	x0 := cur.X * r.cellW
	y0 := cur.Y * r.cellH
	// A wide glyph gets a wide cursor. If the cursor sits on the continuation
	// cell, cover the base cell instead of half a glyph.
	cw := r.cellW
	if cells := s.Row(cur.Y); cur.X < len(cells) {
		switch cells[cur.X].Width {
		case 2:
			cw = 2 * r.cellW
		case 0:
			if cur.X > 0 {
				x0 -= r.cellW
				cw = 2 * r.cellW
			}
		}
	}
	rect := image.Rect(x0, y0, x0+cw, y0+r.cellH)
	c := resolve(s, def, vt.RGBColor(0xff, 0xff, 0xff))

	if hollow {
		// An unfocused cursor is an outline around the whole cell. A hollow
		// bar or underline would be too small to read, so every style uses the
		// same marker; the configured style belongs to the focused pane.
		t := r.cellW / 12
		if t < 1 {
			t = 1
		}
		if t > 2 {
			t = 2
		}
		if cw < 2*t || r.cellH < 2*t {
			t = 1
		}
		strokeRect(r.img, rect, c, t)
		return
	}

	switch cur.Style {
	case vt.CursorBlock:
		if transparent {
			// The cursor must stay opaque over a window background image
			// (CLAUDE.md invariant). Flatten the cell onto the resolved
			// default background first so the translucent cursor blend below
			// composites against the theme, not transparent black.
			flattenRect(r.img, rect, bg)
		}
		blendRect(r.img, rect, c, 150)
	case vt.CursorUnderline:
		h := r.cellH / 8
		if h < 2 {
			h = 2
		}
		fillRect(r.img, image.Rect(x0, y0+r.cellH-h, x0+cw, y0+r.cellH), c)
	case vt.CursorBar:
		w := r.cellW / 6
		if w < 2 {
			w = 2
		}
		fillRect(r.img, image.Rect(x0, y0, x0+w, y0+r.cellH), c)
	}
}

// strokeRect draws a t-pixel outline just inside rect.
func strokeRect(dst *image.RGBA, rect image.Rectangle, c color.NRGBA, t int) {
	b := rect.Intersect(dst.Bounds())
	if t < 1 || b.Empty() {
		return
	}
	if limit := min(b.Dx(), b.Dy()) / 2; t > limit {
		t = limit
	}
	if t < 1 {
		return
	}
	fillRect(dst, image.Rect(b.Min.X, b.Min.Y, b.Max.X, b.Min.Y+t), c)
	fillRect(dst, image.Rect(b.Min.X, b.Max.Y-t, b.Max.X, b.Max.Y), c)
	fillRect(dst, image.Rect(b.Min.X, b.Min.Y+t, b.Min.X+t, b.Max.Y-t), c)
	fillRect(dst, image.Rect(b.Max.X-t, b.Min.Y+t, b.Max.X, b.Max.Y-t), c)
}
