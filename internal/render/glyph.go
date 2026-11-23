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

const (
	maxGlyphs = 4096
	// maxGlyphMaskBytes bounds the rasterised glyph mask cache. Entry count
	// alone is not enough: tall cells or wide clusters can make each mask big.
	maxGlyphMaskBytes = 32 << 20
)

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
	text   string
	r      rune
	cells  int
	bold   bool
	italic bool
}

// styleFace is one parsed alternate face for styled text.
type styleFace struct {
	font *opentype.Font
	face font.Face
}

// faceKey identifies a styled first rune in the face cache.
type faceKey struct {
	ch     rune
	bold   bool
	italic bool
}

// faceChoice is the face serving a styled cell. syntheticBold is set when the
// primary or fallback face is used for bold text and the second-pass
// thickening should be applied.
type faceChoice struct {
	face          font.Face
	syntheticBold bool
}

// parseStyleFaces parses the optional bold, italic and bold-italic faces. It
// closes every face it created if a later style is malformed.
func parseStyleFaces(opts Options, fontPx int) (bold, italic, boldItalic *styleFace, err error) {
	var created []*styleFace
	closeAll := func() {
		for _, sf := range created {
			if sf != nil && sf.face != nil {
				_ = sf.face.Close()
			}
		}
	}
	parse := func(s StyleFont) (*styleFace, error) {
		if len(s.Data) == 0 {
			if s.Index != 0 {
				return nil, fmt.Errorf("render: style font index %d out of range for an empty font", s.Index)
			}
			return nil, nil
		}
		f, err := parseFont(s.Data, s.Index)
		if err != nil {
			return nil, err
		}
		face, err := opentype.NewFace(f, &opentype.FaceOptions{
			Size:    float64(fontPx),
			DPI:     72,
			Hinting: font.HintingFull,
		})
		if err != nil {
			return nil, err
		}
		sf := &styleFace{font: f, face: face}
		created = append(created, sf)
		return sf, nil
	}
	if bold, err = parse(opts.BoldFont); err != nil {
		closeAll()
		return nil, nil, nil, err
	}
	if italic, err = parse(opts.ItalicFont); err != nil {
		closeAll()
		return nil, nil, nil, err
	}
	if boldItalic, err = parse(opts.BoldItalicFont); err != nil {
		closeAll()
		return nil, nil, nil, err
	}
	return bold, italic, boldItalic, nil
}

func (r *Renderer) drawGlyph(ch rune, text string, cells int, dst image.Rectangle, fg color.NRGBA, alpha uint8, bold, italic bool) {
	key := glyphKey{text: text, r: ch, cells: cells, bold: bold, italic: italic}
	mask, ok := r.glyphs[key]
	if ok {
		if elem := r.glyphElems[key]; elem != nil {
			r.glyphLRU.MoveToFront(elem)
		}
	} else {
		choice := faceChoice{face: r.face, syntheticBold: bold}
		if probe := firstRune(ch, text); probe != 0 {
			choice = r.faceForStyle(probe, bold, italic)
		}
		mask = r.rasterize(choice.face, text, ch, cells)
		r.putGlyph(key, mask)
	}

	if alpha < 255 {
		fg.A = uint8(uint16(fg.A) * uint16(alpha) / 255)
	}
	src := r.uniform(fg)
	rect := image.Rect(dst.Min.X, dst.Min.Y, dst.Min.X+mask.Bounds().Dx(), dst.Min.Y+r.cellH)
	draw.DrawMask(r.img, rect, src, image.Point{}, mask, image.Point{}, draw.Over)
	if choice := r.faceForStyle(firstRune(ch, text), bold, italic); choice.syntheticBold {
		boldRect := image.Rect(rect.Min.X+1, rect.Min.Y, rect.Max.X+1, rect.Max.Y)
		draw.DrawMask(r.img, boldRect, src, image.Point{}, mask, image.Point{}, draw.Over)
	}
}

// putGlyph caches one rasterised mask, evicting least-recently-used entries
// until the entry cap and byte budget hold. A mask larger than the whole budget
// is not cached, so one pathological glyph cannot hold the cache at its limit.
func (r *Renderer) putGlyph(key glyphKey, mask *image.Alpha) {
	size := len(mask.Pix)
	limit := r.glyphLimit
	if limit <= 0 {
		limit = maxGlyphMaskBytes
	}
	if size > limit {
		return
	}
	for r.glyphLRU.Len() > 0 && (len(r.glyphs) >= maxGlyphs || r.glyphBytes+size > limit) {
		back := r.glyphLRU.Back()
		old := back.Value.(glyphKey)
		if oldMask := r.glyphs[old]; oldMask != nil {
			r.glyphBytes -= len(oldMask.Pix)
		}
		delete(r.glyphs, old)
		delete(r.glyphElems, old)
		r.glyphLRU.Remove(back)
	}
	r.glyphs[key] = mask
	r.glyphElems[key] = r.glyphLRU.PushFront(key)
	r.glyphBytes += size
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

// faceForStyle returns the face and synthetic-bold decision for a styled
// first rune. A real style face is used when it covers the rune; otherwise the
// regular/fallback face is used and bold text keeps the second-pass
// thickening.
func (r *Renderer) faceForStyle(ch rune, bold, italic bool) faceChoice {
	if !bold && !italic {
		// Plain text still needs the per-rune fallback: a primary family such
		// as Courier can lack Cyrillic or CJK glyphs, and returning r.face here
		// drew its .notdef box instead of the fallback face.
		return faceChoice{face: r.faceFor(ch)}
	}
	key := faceKey{ch: ch, bold: bold, italic: italic}
	if choice, ok := r.runeStyleFace[key]; ok {
		return choice
	}
	choice := faceChoice{face: r.face, syntheticBold: bold}
	if sf := r.styleFaceFor(bold, italic); sf != nil && hasGlyph(sf.font, ch) {
		realBold := sf == r.boldFace || sf == r.boldItalicFace
		choice = faceChoice{face: sf.face, syntheticBold: bold && !realBold}
	} else {
		choice.face = r.faceFor(ch)
	}
	if len(r.runeStyleFace) >= maxGlyphs {
		clear(r.runeStyleFace)
	}
	r.runeStyleFace[key] = choice
	return choice
}

// styleFaceFor picks the closest configured style face. Bold-italic falls back
// to bold, then italic, then the primary face.
func (r *Renderer) styleFaceFor(bold, italic bool) *styleFace {
	switch {
	case bold && italic:
		if r.boldItalicFace != nil {
			return r.boldItalicFace
		}
		if r.boldFace != nil {
			return r.boldFace
		}
		return r.italicFace
	case bold:
		return r.boldFace
	case italic:
		return r.italicFace
	default:
		return nil
	}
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
