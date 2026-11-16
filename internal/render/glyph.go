package render

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"sync"
	"unicode/utf8"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

const maxGlyphs = 4096

var (
	fontOnce sync.Once
	fontData *opentype.Font
	fontErr  error
)

func loadFont() (*opentype.Font, error) {
	fontOnce.Do(func() {
		fontData, fontErr = opentype.Parse(gomono.TTF)
	})
	return fontData, fontErr
}

type glyphKey struct {
	text  string
	r     rune
	cells int
}

// parseFallbackFonts parses the fallback chain at fontPx. It closes any faces
// it already created if a later font is malformed.
func parseFallbackFonts(fonts []FallbackFont, fontPx int) ([]font.Face, []*opentype.Font, error) {
	faces := make([]font.Face, 0, len(fonts))
	parsed := make([]*opentype.Font, 0, len(fonts))
	closeAll := func() {
		for _, face := range faces {
			_ = face.Close()
		}
	}
	for i, fb := range fonts {
		if len(fb.Data) == 0 {
			continue
		}
		coll, err := opentype.ParseCollection(fb.Data)
		if err != nil {
			closeAll()
			return nil, nil, fmt.Errorf("render: fallback font %d: %w", i, err)
		}
		if fb.Index < 0 || fb.Index >= coll.NumFonts() {
			closeAll()
			return nil, nil, fmt.Errorf("render: fallback font %d: index %d out of range (%d faces)",
				i, fb.Index, coll.NumFonts())
		}
		f, err := coll.Font(fb.Index)
		if err != nil {
			closeAll()
			return nil, nil, fmt.Errorf("render: fallback font %d: %w", i, err)
		}
		face, err := opentype.NewFace(f, &opentype.FaceOptions{
			Size:    float64(fontPx),
			DPI:     72,
			Hinting: font.HintingFull,
		})
		if err != nil {
			closeAll()
			return nil, nil, fmt.Errorf("render: fallback font %d: %w", i, err)
		}
		faces = append(faces, face)
		parsed = append(parsed, f)
	}
	return faces, parsed, nil
}

// parseFont parses a font file and selects one face. ParseCollection also
// accepts a plain TTF/OTF, so it handles both single fonts and collections
// without relying on the file extension.
func parseFont(data []byte, index int) (*opentype.Font, error) {
	if index < 0 {
		return nil, fmt.Errorf("render: font index %d is negative", index)
	}
	coll, err := opentype.ParseCollection(data)
	if err != nil {
		return nil, fmt.Errorf("render: parse font data: %w", err)
	}
	if index >= coll.NumFonts() {
		return nil, fmt.Errorf("render: font index %d out of range (%d face(s))", index, coll.NumFonts())
	}
	f, err := coll.Font(index)
	if err != nil {
		return nil, fmt.Errorf("render: load font face %d: %w", index, err)
	}
	return f, nil
}

func (r *Renderer) drawGlyph(ch rune, text string, cells int, dst image.Rectangle, fg color.NRGBA, alpha uint8, bold bool) {
	key := glyphKey{text: text, r: ch, cells: cells}
	mask, ok := r.glyphs[key]
	if ok {
		if elem := r.glyphElems[key]; elem != nil {
			r.glyphLRU.MoveToFront(elem)
		}
	} else {
		face := r.face
		if probe := firstRune(ch, text); probe != 0 {
			face = r.faceFor(probe)
		}
		mask = r.rasterize(face, text, ch, cells)
		if len(r.glyphs) >= maxGlyphs {
			if back := r.glyphLRU.Back(); back != nil {
				old := back.Value.(glyphKey)
				delete(r.glyphs, old)
				delete(r.glyphElems, old)
				r.glyphLRU.Remove(back)
			}
		}
		r.glyphs[key] = mask
		r.glyphElems[key] = r.glyphLRU.PushFront(key)
	}

	if alpha < 255 {
		fg.A = uint8(uint16(fg.A) * uint16(alpha) / 255)
	}
	src := r.uniform(fg)
	rect := image.Rect(dst.Min.X, dst.Min.Y, dst.Min.X+mask.Bounds().Dx(), dst.Min.Y+r.cellH)
	draw.DrawMask(r.img, rect, src, image.Point{}, mask, image.Point{}, draw.Over)
	if bold {
		boldRect := image.Rect(rect.Min.X+1, rect.Min.Y, rect.Max.X+1, rect.Max.Y)
		draw.DrawMask(r.img, boldRect, src, image.Point{}, mask, image.Point{}, draw.Over)
	}
}

// covered reports whether the primary or a fallback monochrome font has a
// glyph for ch.
func (r *Renderer) covered(ch rune) bool {
	if hasGlyph(r.font, ch) {
		return true
	}
	for _, f := range r.fallbackFonts {
		if hasGlyph(f, ch) {
			return true
		}
	}
	return false
}

// firstRune returns the rune used to choose a face for a cell: the explicit
// rune, or the first rune of a cluster.
func firstRune(ch rune, text string) rune {
	if ch != 0 {
		return ch
	}
	if text == "" {
		return 0
	}
	r, _ := utf8.DecodeRuneInString(text)
	return r
}

// faceFor returns the primary face when it has a glyph for r, otherwise the
// first fallback font that does. Results are cached per rune; a nil entry
// means the primary face.
func (r *Renderer) faceFor(ch rune) font.Face {
	if face, ok := r.runeFace[ch]; ok {
		return face
	}
	face := r.face
	if !hasGlyph(r.font, ch) {
		for i, fb := range r.fallbackFonts {
			if hasGlyph(fb, ch) {
				face = r.fallbackFaces[i]
				break
			}
		}
	}
	if len(r.runeFace) >= maxGlyphs {
		clear(r.runeFace)
	}
	r.runeFace[ch] = face
	return face
}

// hasGlyph reports whether f has a real glyph for r. Glyph index zero is the
// .notdef entry, which several fonts return without an error for a missing
// rune.
func hasGlyph(f *opentype.Font, r rune) bool {
	if f == nil {
		return false
	}
	var buf sfnt.Buffer
	g, err := f.GlyphIndex(&buf, r)
	return err == nil && g != 0
}

func (r *Renderer) rasterize(face font.Face, text string, ch rune, cells int) *image.Alpha {
	w := r.cellW * cells
	if w < 1 {
		w = 1
	}
	if text == "" {
		text = string(ch)
	}
	mask := image.NewAlpha(image.Rect(0, 0, w, r.cellH))
	d := font.Drawer{
		Dst:  mask,
		Src:  image.White,
		Face: face,
		Dot:  fixed.P(0, r.ascent),
	}
	d.DrawString(text)
	return mask
}
