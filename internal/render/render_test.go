package render

import (
	"bytes"
	"image"
	"image/color"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/sfnt"

	"github.com/kiltum/term/internal/fonts"
	"github.com/kiltum/term/internal/selection"
	"github.com/kiltum/term/vt"
)

func testRenderer(t *testing.T, s *vt.Screen, fontPx int) (*Renderer, int, int) {
	t.Helper()
	r, err := New(fontPx)
	if err != nil {
		t.Fatal(err)
	}
	cw, ch := r.CellSize()
	cols, rows := s.Size()
	r.Resize(cols*cw, rows*ch)
	return r, cw, ch
}

// TestTransparentDefaultCells proves a window background image can show through
// default-background cells while explicit backgrounds and highlights stay
// visible.
func TestTransparentDefaultCells(t *testing.T) {
	s := vt.New(3, 1)
	s.Write([]byte("\x1b[41mX\x1b[0m "))
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()

	view := View{TransparentBackground: true, CursorOn: false}
	r.Draw(s, vt.Damage{Full: true}, view)
	// Cell 0 has an explicit red background.
	if got := r.Image().RGBAAt(cw/2, ch/2); got.A != 255 || got.R <= got.G {
		t.Fatalf("explicit background = %+v, want opaque red", got)
	}
	// Cell 2 is an untouched default cell: transparent for the window image.
	if got := r.Image().RGBAAt(2*cw+cw/2, ch/2); got.A != 0 {
		t.Fatalf("default cell alpha = %d, want 0", got.A)
	}

	// A selection tint over a default cell remains visible.
	sel := selection.Range{
		Anchor: selection.Point{Row: 0, Col: 2},
		Focus:  selection.Point{Row: 0, Col: 2},
	}
	view.Selection = &sel
	view.ScrollOffset = 0
	r.Draw(s, vt.Damage{Full: true}, view)
	if got := r.Image().RGBAAt(2*cw+cw/2, ch/2); got.A == 0 {
		t.Fatal("selection over a transparent cell is invisible")
	}
}

// TestSnapshotMatchesLiveDraw proves a RenderSnapshot draws the same frame as
// the live screen, so the UI can release the session lock before compositing.
func TestSnapshotMatchesLiveDraw(t *testing.T) {
	s := vt.New(8, 3)
	s.Write([]byte("\x1b[38;2;200;30;40mred\x1b[0m\nplain\ntext\nmore"))
	r, _, _ := testRenderer(t, s, 16)
	defer r.Close()

	r.Draw(s, vt.Damage{Full: true}, View{ScrollOffset: 1, CursorOn: true})
	live := append([]byte(nil), r.Image().Pix...)

	var snap vt.RenderSnapshot
	s.FillRenderSnapshot(&snap, 1, r.ViewportRows())
	r.Draw(&snap, vt.Damage{Full: true}, View{ScrollOffset: 1, CursorOn: true})
	if !bytes.Equal(live, r.Image().Pix) {
		t.Fatal("snapshot frame differs from the live-screen frame")
	}
}

// TestStyleFaceSelection proves bold/italic cells use their configured faces
// instead of synthesizing every style from the primary face.
func TestStyleFaceSelection(t *testing.T) {
	if _, err := os.Stat("/System/Library/Fonts/Menlo.ttc"); err != nil {
		t.Skip("Menlo is not installed")
	}
	regular, _, err := fonts.ResolveStyle("Menlo", "", 0, fonts.StyleRegular)
	if err != nil {
		t.Fatal(err)
	}
	bold, _, err := fonts.ResolveStyle("Menlo", "", 0, fonts.StyleBold)
	if err != nil {
		t.Fatal(err)
	}
	italic, _, err := fonts.ResolveStyle("Menlo", "", 0, fonts.StyleItalic)
	if err != nil {
		t.Fatal(err)
	}
	boldItalic, _, err := fonts.ResolveStyle("Menlo", "", 0, fonts.StyleBoldItalic)
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewWithOptions(Options{
		FontPx:         16,
		FontData:       regular.Data,
		FontIndex:      regular.Index,
		BoldFont:       StyleFont{Data: bold.Data, Index: bold.Index},
		ItalicFont:     StyleFont{Data: italic.Data, Index: italic.Index},
		BoldItalicFont: StyleFont{Data: boldItalic.Data, Index: boldItalic.Index},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	plain := r.faceForStyle('A', false, false)
	if plain.face != r.face || plain.syntheticBold {
		t.Fatalf("plain choice = %+v, want the primary face", plain)
	}
	boldChoice := r.faceForStyle('A', true, false)
	if boldChoice.face == r.face || boldChoice.syntheticBold {
		t.Fatalf("bold choice = %+v, want a real bold face", boldChoice)
	}
	italicChoice := r.faceForStyle('A', false, true)
	if italicChoice.face == r.face || italicChoice.syntheticBold {
		t.Fatalf("italic choice = %+v, want a real italic face", italicChoice)
	}
	biChoice := r.faceForStyle('A', true, true)
	if biChoice.face == r.face || biChoice.syntheticBold {
		t.Fatalf("bold-italic choice = %+v, want a real bold-italic face", biChoice)
	}
}

// TestLigaturesStayOnRegularRuns proves styled cells do not enter shaped runs,
// where they would be drawn with the regular face.
func TestLigaturesStayOnRegularRuns(t *testing.T) {
	r, err := NewWithOptions(Options{FontPx: 16, Ligatures: true})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if !r.ligatureCell(vt.Cell{Rune: '>', Width: 1}) {
		t.Fatal("regular ASCII was excluded from ligature runs")
	}
	for _, attr := range []vt.Attr{vt.AttrBold, vt.AttrItalic} {
		if r.ligatureCell(vt.Cell{Rune: '>', Width: 1, Attr: attr}) {
			t.Fatalf("attr %v entered a ligature run", attr)
		}
	}
}

// TestGlyphCacheIsLRU proves the cache evicts one glyph at a time instead of
// flushing wholesale, so cycling a large character set does not rasterise the
// whole page again.
func TestGlyphCacheIsLRU(t *testing.T) {
	r, err := New(16)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.Resize(r.cellW, r.cellH)
	fg := color.NRGBA{R: 255, A: 255}
	for i := 0; i < maxGlyphs+64; i++ {
		r.drawGlyph(rune(0x1000+i), "", 1, image.Rect(0, 0, r.cellW, r.cellH), fg, 255, false, false)
	}
	if got := len(r.glyphs); got > maxGlyphs {
		t.Fatalf("glyph cache grew to %d", got)
	}
	if r.glyphLRU.Len() != len(r.glyphs) {
		t.Fatalf("LRU has %d entries for %d glyphs", r.glyphLRU.Len(), len(r.glyphs))
	}
}

// TestFallbackFaceSelection checks that a rune missing from the primary face
// uses a fallback font, while a covered rune keeps the primary.
func TestFallbackFaceSelection(t *testing.T) {
	const stixPath = "/System/Library/Fonts/Supplemental/STIXTwoMath.otf"
	data, err := os.ReadFile(stixPath)
	if err != nil {
		t.Skip("STIX Two Math is not installed")
	}
	r, err := NewWithOptions(Options{
		FontPx:        16,
		FallbackFonts: []FallbackFont{{Data: data}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	// U+1D5C1 MATHEMATICAL SANS-SERIF BOLD SMALL H is not in Go Mono.
	if got := r.faceFor(0x1D5C1); got == r.face {
		t.Fatal("missing rune used the primary face")
	}
	if got := r.faceFor('A'); got != r.face {
		t.Fatal("covered rune did not use the primary face")
	}
	// Plain (non-bold) text must take the same fallback path; otherwise a
	// primary font without Cyrillic draws its .notdef box.
	if plain := r.faceForStyle(0x1D5C1, false, false); plain.face == r.face {
		t.Fatal("plain styled text bypassed the fallback face")
	}
	// The fallback mask must actually contain ink.
	mask := r.rasterize(r.faceFor(0x1D5C1), "", 0x1D5C1, 1)
	ink := false
	for _, v := range mask.Pix {
		if v != 0 {
			ink = true
			break
		}
	}
	if !ink {
		t.Fatal("fallback glyph rasterized empty")
	}
}

func TestEmojiPresentation(t *testing.T) {
	cases := map[string]bool{
		"😀": true, "🚀": true, "❤️": true, "👍🏽": true, "🇺🇦": true,
		"❤": false, "★": false, "A": false, "①": false,
	}
	for text, want := range cases {
		if got := emojiPresentation(text); got != want {
			t.Errorf("emojiPresentation(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestColorEmojiDrawsAndCaches(t *testing.T) {
	s := vt.New(6, 1)
	s.Write([]byte("😀"))
	calls := 0
	r, err := NewWithOptions(Options{
		FontPx: 16,
		ColorGlyph: func(_ string, width, height int) (image.Image, bool) {
			calls++
			img := image.NewRGBA(image.Rect(0, 0, width, height))
			for i := 0; i < len(img.Pix); i += 4 {
				img.Pix[i] = 255
				img.Pix[i+1] = 20
				img.Pix[i+2] = 30
				img.Pix[i+3] = 255
			}
			return img, true
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	cw, ch := r.CellSize()
	r.Resize(6*cw, ch)
	r.Draw(s, vt.Damage{Full: true}, View{CursorOn: false})
	got := r.Image().RGBAAt(cw/2, ch/2)
	if got.R < 200 || got.G > 60 || got.B > 60 {
		t.Fatalf("emoji pixel = %+v, want the color raster", got)
	}
	// A second frame must reuse the cached glyph.
	r.Draw(s, vt.Damage{Full: true}, View{CursorOn: false})
	if calls != 1 {
		t.Fatalf("color provider called %d times, want 1", calls)
	}
}

func TestColorEmojiSkipsText(t *testing.T) {
	s := vt.New(4, 1)
	s.Write([]byte("A"))
	called := false
	r, err := NewWithOptions(Options{
		FontPx: 16,
		ColorGlyph: func(_ string, _ int, _ int) (image.Image, bool) {
			called = true
			return nil, false
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	cw, ch := r.CellSize()
	r.Resize(4*cw, ch)
	r.Draw(s, vt.Damage{Full: true}, View{CursorOn: false})
	if called {
		t.Fatal("color glyph provider was called for plain text")
	}
}

func TestColorEmojiAsyncDoesNotBlock(t *testing.T) {
	s := vt.New(4, 1)
	s.Write([]byte("😀"))
	ready := make(chan struct{}, 1)
	r, err := NewWithOptions(Options{
		FontPx: 16,
		ColorGlyph: func(_ string, width, height int) (image.Image, bool) {
			time.Sleep(80 * time.Millisecond)
			img := image.NewRGBA(image.Rect(0, 0, width, height))
			for i := 0; i < len(img.Pix); i += 4 {
				img.Pix[i] = 255
				img.Pix[i+1] = 10
				img.Pix[i+2] = 20
				img.Pix[i+3] = 255
			}
			return img, true
		},
		Invalidate: func() {
			select {
			case ready <- struct{}{}:
			default:
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	cw, ch := r.CellSize()
	r.Resize(4*cw, ch)
	start := time.Now()
	r.Draw(s, vt.Damage{Full: true}, View{CursorOn: false})
	if elapsed := time.Since(start); elapsed > 50*time.Millisecond {
		t.Fatalf("Draw blocked for %v on a slow emoji provider", elapsed)
	}
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("color worker never finished")
	}
	r.Draw(s, vt.Damage{Full: true}, View{CursorOn: false})
	got := r.Image().RGBAAt(cw/2, ch/2)
	if got.R < 200 || got.G > 40 {
		t.Fatalf("emoji pixel after worker = %+v", got)
	}
}

func TestRendererMetrics(t *testing.T) {
	r, err := New(16)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	cw, ch := r.CellSize()
	if cw <= 0 || ch <= 0 {
		t.Fatalf("cell size = %dx%d", cw, ch)
	}
	if r.FontSize() != 16 {
		t.Fatalf("font size = %d", r.FontSize())
	}
}

// TestNewWithOptionsMatchesNew proves the options path with Go Mono data and
// the natural line height is byte-for-byte identical to New.
func TestNewWithOptionsMatchesNew(t *testing.T) {
	s := vt.New(6, 2)
	s.Write([]byte("\x1b[?25lHello"))

	plain, err := New(16)
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	custom, err := NewWithOptions(Options{FontPx: 16, FontData: gomono.TTF})
	if err != nil {
		t.Fatal(err)
	}
	defer custom.Close()

	pw, ph := plain.CellSize()
	cw, ch := custom.CellSize()
	if pw != cw || ph != ch {
		t.Fatalf("cell size New = %dx%d, NewWithOptions = %dx%d", pw, ph, cw, ch)
	}
	if plain.FontSize() != custom.FontSize() {
		t.Fatalf("font size New = %d, NewWithOptions = %d", plain.FontSize(), custom.FontSize())
	}

	plain.Resize(6*pw, 2*ph)
	custom.Resize(6*cw, 2*ch)
	plain.Draw(s, vt.Damage{Full: true}, View{})
	custom.Draw(s, vt.Damage{Full: true}, View{})
	if !bytes.Equal(plain.Image().Pix, custom.Image().Pix) {
		t.Fatal("renderer output differs from New at the natural line height")
	}
}

// TestLineHeightScalesCellAndCentersGlyph checks that a multiplier grows the
// cell, keeps the glyph inked inside it, and centers the ink vertically.
func TestLineHeightScalesCellAndCentersGlyph(t *testing.T) {
	s := vt.New(4, 2)
	s.Write([]byte("\x1b[?25lA"))

	plain, err := New(16)
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	pw, ph := plain.CellSize()

	tall, err := NewWithOptions(Options{FontPx: 16, FontData: gomono.TTF, LineHeight: 1.5})
	if err != nil {
		t.Fatal(err)
	}
	defer tall.Close()
	cw, ch := tall.CellSize()
	if cw != pw {
		t.Fatalf("cell width = %d, want %d (line height must not change width)", cw, pw)
	}
	if ch <= ph {
		t.Fatalf("cell height = %d, want more than the natural %d", ch, ph)
	}

	tall.Resize(4*cw, 2*ch)
	tall.Draw(s, vt.Damage{Full: true}, View{})

	img := tall.Image()
	bg := img.RGBAAt(3*cw+cw/2, ch+ch/2) // blank cell on the second row
	top, bottom, ok := inkRows(img, image.Rect(0, 0, cw, ch), bg)
	if !ok {
		t.Fatal("line height 1.5 drew no glyph pixels")
	}
	if top < 0 || bottom >= ch {
		t.Fatalf("ink rows %d..%d outside cell height %d", top, bottom, ch)
	}
	// The baseline shift centers the glyph: its ink center stays near the cell
	// center rather than hugging the top.
	inkCenter := (top + bottom) / 2
	if delta := inkCenter - ch/2; delta < -2 || delta > 2 {
		t.Fatalf("ink center = %d, cell center = %d (glyph not vertically centered)", inkCenter, ch/2)
	}
}

// inkRows returns the first and last rows containing a pixel other than bg
// inside rect.
func inkRows(img *image.RGBA, rect image.Rectangle, bg color.RGBA) (top, bottom int, ok bool) {
	rect = rect.Intersect(img.Bounds())
	top, bottom = -1, -1
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := rect.Min.X; x < rect.Max.X; x++ {
			if img.RGBAAt(x, y) != bg {
				if top < 0 {
					top = y
				}
				bottom = y
				break
			}
		}
	}
	return top, bottom, top >= 0
}

func TestNewWithOptionsInvalidFont(t *testing.T) {
	r, err := NewWithOptions(Options{FontPx: 16, FontData: []byte("not a font")})
	if err == nil {
		r.Close()
		t.Fatal("expected an error for malformed font data")
	}
	if r != nil {
		t.Fatal("renderer must be nil on error")
	}
}

func TestNewWithOptionsFontIndexBounds(t *testing.T) {
	// Go Mono is a single-face font: index 1 is out of range.
	if r, err := NewWithOptions(Options{FontPx: 16, FontData: gomono.TTF, FontIndex: 1}); err == nil {
		r.Close()
		t.Fatal("expected an out-of-range error")
	}
	if r, err := NewWithOptions(Options{FontPx: 16, FontData: gomono.TTF, FontIndex: -1}); err == nil {
		r.Close()
		t.Fatal("expected a negative-index error")
	}
	// The embedded font has exactly one face too.
	if r, err := NewWithOptions(Options{FontPx: 16, FontIndex: 1}); err == nil {
		r.Close()
		t.Fatal("expected an out-of-range error for the embedded font")
	}
}

func TestNewWithOptionsLineHeightDefaults(t *testing.T) {
	base, err := New(16)
	if err != nil {
		t.Fatal(err)
	}
	_, wantH := base.CellSize()
	base.Close()

	for _, lh := range []float64{0, -1, 1} {
		r, err := NewWithOptions(Options{FontPx: 16, LineHeight: lh})
		if err != nil {
			t.Fatalf("line height %v: %v", lh, err)
		}
		_, h := r.CellSize()
		r.Close()
		if h != wantH {
			t.Fatalf("line height %v: cell height = %d, want natural %d", lh, h, wantH)
		}
	}

	// A tight multiplier shrinks the cell but never below the font size.
	tight, err := NewWithOptions(Options{FontPx: 16, LineHeight: 0.5})
	if err != nil {
		t.Fatal(err)
	}
	cw, ch := tight.CellSize()
	if ch != 16 {
		tight.Close()
		t.Fatalf("tight cell height = %d, want the font size 16", ch)
	}
	s := vt.New(4, 2)
	s.Write([]byte("\x1b[?25lg"))
	tight.Resize(4*cw, 2*ch)
	tight.Draw(s, vt.Damage{Full: true}, View{})
	tight.Close()

	// An absurd multiplier fails cleanly instead of allocating a huge cell.
	if r, err := NewWithOptions(Options{FontPx: 16, LineHeight: 1e9}); err == nil {
		r.Close()
		t.Fatal("expected an error for an oversized line height")
	}
}

func TestRendererDrawsGlyph(t *testing.T) {
	s := vt.New(10, 3)
	s.Write([]byte("A"))
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()

	r.Draw(s, vt.Damage{Full: true}, View{CursorOn: true})
	img := r.Image()
	bg := img.RGBAAt(cw/2, 2*ch+ch/2)

	found := false
	for y := 0; y < ch && !found; y++ {
		for x := 0; x < cw; x++ {
			if img.RGBAAt(x, y) != bg {
				found = true
				break
			}
		}
	}
	if !found {
		t.Fatal("no glyph pixels drawn in the first cell")
	}
}

func TestRendererBackgroundColor(t *testing.T) {
	s := vt.New(10, 2)
	s.Write([]byte("\x1b[?25l\x1b[48;2;10;20;30m "))
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()

	r.Draw(s, vt.Damage{Full: true}, View{CursorOn: true})
	got := r.Image().RGBAAt(cw/2, ch/2)
	want := color.RGBA{R: 10, G: 20, B: 30, A: 255}
	if got != want {
		t.Fatalf("background = %+v, want %+v", got, want)
	}
}

func TestRendererWideAndEmojiDoNotPanic(t *testing.T) {
	s := vt.New(12, 3)
	s.Write([]byte("界👨‍👩‍👧"))
	r, _, _ := testRenderer(t, s, 16)
	defer r.Close()
	r.Draw(s, vt.Damage{Full: true}, View{CursorOn: true})
}

func TestRendererSmallFont(t *testing.T) {
	s := vt.New(5, 2)
	r, cw, ch := testRenderer(t, s, 12)
	defer r.Close()
	if cw <= 0 || ch <= 0 {
		t.Fatalf("cell size = %dx%d", cw, ch)
	}
	r.Draw(s, vt.Damage{Full: true}, View{CursorOn: true})
}

func TestRendererResizeRepaints(t *testing.T) {
	s := vt.New(4, 2)
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()
	r.Draw(s, vt.Damage{Full: true}, View{CursorOn: true})

	r.Resize(cw*10, ch*5)
	r.Draw(s, vt.Damage{}, View{CursorOn: true})
	img := r.Image()
	if got := img.RGBAAt(img.Bounds().Dx()-1, img.Bounds().Dy()-1); got.A != 255 {
		t.Fatalf("resized corner alpha = %d", got.A)
	}
}

func TestRendererScrollbackView(t *testing.T) {
	s := vt.New(5, 2)
	s.Write([]byte("1\r\n2\r\n3")) // scrollback: "1"; screen: "2","3"
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()

	r.Draw(s, vt.Damage{Full: true}, View{ScrollOffset: 1})
	topScrolled := pixelRow(r.Image(), 0, cw, ch)
	bottomScrolled := pixelRow(r.Image(), 1, cw, ch)

	r.Draw(s, vt.Damage{Full: true}, View{ScrollOffset: 0})
	topLive := pixelRow(r.Image(), 0, cw, ch)
	bottomLive := pixelRow(r.Image(), 1, cw, ch)

	if bytes.Equal(topScrolled, topLive) {
		t.Fatal("scrolled top row should show scrollback content")
	}
	if !bytes.Equal(bottomScrolled, topLive) {
		t.Fatal("scrolled bottom row should show the live screen's first row")
	}
	if bytes.Equal(bottomScrolled, bottomLive) {
		t.Fatal("scrolled and live bottom rows should differ")
	}
}

func TestRendererWideCursor(t *testing.T) {
	s := vt.New(5, 1)
	s.Write([]byte("界"))
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()

	for _, col := range []int{1, 2} { // lead cell, then continuation cell
		s.Write([]byte("\x1b[1;" + string(rune('0'+col)) + "H"))
		r.Draw(s, vt.Damage{Full: true}, View{CursorOn: false})
		off0 := r.Image().RGBAAt(cw/2, ch/2)
		off1 := r.Image().RGBAAt(cw+cw/2, ch/2)
		r.Draw(s, vt.Damage{Full: true}, View{CursorOn: true})
		on0 := r.Image().RGBAAt(cw/2, ch/2)
		on1 := r.Image().RGBAAt(cw+cw/2, ch/2)
		if on0 == off0 || on1 == off1 {
			t.Fatalf("cursor at column %d did not cover both halves of the wide glyph", col)
		}
	}
}

func TestRendererCursorBlink(t *testing.T) {
	s := vt.New(5, 2)
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()

	r.Draw(s, vt.Damage{Full: true}, View{CursorOn: true})
	on := r.Image().RGBAAt(cw/2, ch/2)

	r.Draw(s, vt.Damage{}, View{CursorOn: false})
	off := r.Image().RGBAAt(cw/2, ch/2)
	background := r.Image().RGBAAt(cw/2, ch+ch/2)

	if on == off {
		t.Fatal("cursor phase did not change the cursor cell")
	}
	if off != background {
		t.Fatalf("cursor cell after blink-off = %+v, background = %+v", off, background)
	}
}

func TestRendererHollowCursor(t *testing.T) {
	s := vt.New(5, 2)
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()

	// The configured style must not matter: every unfocused cursor is a hollow
	// outline around the whole cell.
	for _, style := range []string{"1", "4", "6"} {
		s.Write([]byte("\x1b[" + style + " q"))
		r.Draw(s, vt.Damage{Full: true}, View{CursorOn: true, CursorHollow: true})
		img := r.Image()
		background := img.RGBAAt(cw/2, ch+ch/2)
		border := img.RGBAAt(0, 0)
		center := img.RGBAAt(cw/2, ch/2)
		if border == background {
			t.Fatalf("style %s: hollow cursor drew no outline", style)
		}
		if center != background {
			t.Fatalf("style %s: hollow cursor filled the cell: %+v, background %+v", style, center, background)
		}
	}
}

func pixelRow(img *image.RGBA, y, cellW, cellH int) []byte {
	rect := image.Rect(0, y*cellH, cellW, (y+1)*cellH)
	out := make([]byte, 0, rect.Dx()*rect.Dy()*4)
	for yy := rect.Min.Y; yy < rect.Max.Y; yy++ {
		start := img.PixOffset(rect.Min.X, yy)
		out = append(out, img.Pix[start:start+rect.Dx()*4]...)
	}
	return out
}

func TestRendererReverseVideoSwapsDefaults(t *testing.T) {
	s := vt.New(4, 2)
	s.SetDefaultColors(vt.RGBColor(0xe6, 0xe6, 0xe6), vt.RGBColor(0x14, 0x14, 0x14), vt.RGBColor(0xe6, 0xe6, 0xe6))
	s.Write([]byte("\x1b[?25l\x1b[?5h"))
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()

	r.Draw(s, vt.Damage{Full: true}, View{})
	got := r.Image().RGBAAt(cw/2, ch/2)
	want := color.RGBA{R: 0xe6, G: 0xe6, B: 0xe6, A: 255}
	if got != want {
		t.Fatalf("reverse-video background = %+v, want %+v", got, want)
	}
}

func TestRendererReverseVideoCancelsSGRReverse(t *testing.T) {
	s := vt.New(4, 2)
	s.SetDefaultColors(vt.RGBColor(0xe6, 0xe6, 0xe6), vt.RGBColor(0x14, 0x14, 0x14), vt.RGBColor(0xe6, 0xe6, 0xe6))
	s.Write([]byte("\x1b[?25l\x1b[?5h\x1b[7m "))
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()

	r.Draw(s, vt.Damage{Full: true}, View{})
	got := r.Image().RGBAAt(cw/2, ch/2)
	want := color.RGBA{R: 0x14, G: 0x14, B: 0x14, A: 255}
	if got != want {
		t.Fatalf("double reverse background = %+v, want %+v", got, want)
	}
}

func TestRendererReverseVideoSwapsExplicitColors(t *testing.T) {
	s := vt.New(4, 2)
	s.Write([]byte("\x1b[?25l\x1b[?5h\x1b[31;42m "))
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()

	r.Draw(s, vt.Damage{Full: true}, View{})
	got := r.Image().RGBAAt(cw/2, ch/2)
	pal := s.PaletteColor(1) // red becomes the background
	want := color.RGBA{R: pal.R, G: pal.G, B: pal.B, A: 255}
	if got != want {
		t.Fatalf("swapped cell background = %+v, want %+v", got, want)
	}
}

var underlineStyles = []struct {
	name  string
	style vt.UnderlineStyle
}{
	{"single", vt.UnderlineSingle},
	{"double", vt.UnderlineDouble},
	{"curly", vt.UnderlineCurly},
	{"dotted", vt.UnderlineDotted},
	{"dashed", vt.UnderlineDashed},
}

func drawTestUnderline(style vt.UnderlineStyle) *image.RGBA {
	const w, h = 16, 24
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	drawUnderline(img, img.Bounds(), color.NRGBA{R: 255, G: 255, B: 255, A: 255}, style)
	return img
}

// underlineSignature renders the lit pixels of an image as a string so two
// underline styles can be compared directly.
func underlineSignature(img *image.RGBA) string {
	var b strings.Builder
	bounds := img.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if img.RGBAAt(x, y).R > 0 {
				b.WriteByte('#')
			} else {
				b.WriteByte('.')
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func litRows(img *image.RGBA) []int {
	var rows []int
	for y := img.Bounds().Min.Y; y < img.Bounds().Max.Y; y++ {
		for x := img.Bounds().Min.X; x < img.Bounds().Max.X; x++ {
			if img.RGBAAt(x, y).R > 0 {
				rows = append(rows, y)
				break
			}
		}
	}
	return rows
}

func litColumns(img *image.RGBA, y0, y1 int) []int {
	var cols []int
	for x := img.Bounds().Min.X; x < img.Bounds().Max.X; x++ {
		for y := y0; y < y1; y++ {
			if img.RGBAAt(x, y).R > 0 {
				cols = append(cols, x)
				break
			}
		}
	}
	return cols
}

// runLengths returns the lengths of consecutive lit runs in cols.
func runLengths(cols []int) []int {
	var runs []int
	for i := 0; i < len(cols); {
		j := i + 1
		for j < len(cols) && cols[j] == cols[j-1]+1 {
			j++
		}
		runs = append(runs, j-i)
		i = j
	}
	return runs
}

// cellPixel returns the center pixel of a cell, which is background for a
// blank cell.
func cellPixel(img *image.RGBA, x, y, cellW, cellH int) color.RGBA {
	return img.RGBAAt(x*cellW+cellW/2, y*cellH+cellH/2)
}

// cellPixels copies every pixel of a cell, so glyph-bearing cells can be
// compared without assuming where the ink lands.
func cellPixels(img *image.RGBA, cellW, cellH int) []byte {
	rect := image.Rect(0, 0, cellW, cellH)
	out := make([]byte, 0, rect.Dx()*rect.Dy()*4)
	for yy := rect.Min.Y; yy < rect.Max.Y; yy++ {
		start := img.PixOffset(rect.Min.X, yy)
		out = append(out, img.Pix[start:start+rect.Dx()*4]...)
	}
	return out
}

// TestUnderlineStylesDistinct proves every SGR underline style produces a
// different pixel pattern.
func TestUnderlineStylesDistinct(t *testing.T) {
	seen := map[string]string{}
	for _, tc := range underlineStyles {
		img := drawTestUnderline(tc.style)
		sig := underlineSignature(img)
		if strings.Trim(sig, ".\n") == "" {
			t.Fatalf("%s underline drew nothing", tc.name)
		}
		if other, ok := seen[sig]; ok {
			t.Fatalf("%s and %s underline patterns are identical", tc.name, other)
		}
		seen[sig] = tc.name
	}
}

// TestUnderlinePatterns checks the geometry of each style: one row for single,
// two bands for double, a zigzag for curly, and short vs long dashes.
func TestUnderlinePatterns(t *testing.T) {
	const (
		w = 16
		h = 24
	)
	baseline := h - h/12 - 1 // drawUnderline's lower band for h=24
	band := func(img *image.RGBA) []int {
		return litColumns(img, baseline, baseline+h/12)
	}

	single := drawTestUnderline(vt.UnderlineSingle)
	if got := litRows(single); len(got) != 2 || got[0] != baseline || got[1] != baseline+1 {
		t.Fatalf("single lit rows = %v, want [%d %d]", got, baseline, baseline+1)
	}
	if cols := band(single); len(cols) != w {
		t.Fatalf("single lit columns = %d, want %d", len(cols), w)
	}

	double := drawTestUnderline(vt.UnderlineDouble)
	if got := litRows(double); len(got) != 4 {
		t.Fatalf("double lit rows = %v, want four rows", got)
	}

	curly := drawTestUnderline(vt.UnderlineCurly)
	tops := map[int]bool{}
	for x := 0; x < w; x++ {
		top := -1
		for y := 0; y < h; y++ {
			if curly.RGBAAt(x, y).R > 0 {
				top = y
				break
			}
		}
		if top < 0 {
			t.Fatalf("curly column %d has no pixel", x)
		}
		tops[top] = true
	}
	if len(tops) < 3 {
		t.Fatalf("curly top rows = %v, want a zigzag", tops)
	}

	dotted := drawTestUnderline(vt.UnderlineDotted)
	dottedCols := band(dotted)
	dottedRuns := runLengths(dottedCols)
	if len(dottedRuns) < 2 || dottedRuns[0] >= 3 {
		t.Fatalf("dotted runs = %v, want short gaps", dottedRuns)
	}

	dashed := drawTestUnderline(vt.UnderlineDashed)
	dashedCols := band(dashed)
	dashedRuns := runLengths(dashedCols)
	if len(dashedRuns) < 2 || dashedRuns[0] <= dottedRuns[0] {
		t.Fatalf("dashed runs = %v, dotted runs = %v", dashedRuns, dottedRuns)
	}
}

// TestUnderlineSmallSizesNoPanic sweeps tiny cells and fonts, where the
// underline height and wave amplitude clamp to one pixel.
func TestUnderlineSmallSizesNoPanic(t *testing.T) {
	c := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	for _, tc := range underlineStyles {
		for w := 1; w <= 10; w++ {
			for h := 1; h <= 24; h++ {
				img := image.NewRGBA(image.Rect(0, 0, w, h))
				drawUnderline(img, img.Bounds(), c, tc.style)
			}
		}
	}

	s := vt.New(5, 2)
	s.Write([]byte("\x1b[?25l\x1b[4:3mabc\x1b[4:2mde"))
	for fontPx := 6; fontPx <= 12; fontPx++ {
		r, err := New(fontPx)
		if err != nil {
			t.Fatal(err)
		}
		cw, ch := r.CellSize()
		r.Resize(5*cw, 2*ch)
		r.Draw(s, vt.Damage{Full: true}, View{})
		r.Close()
	}
}

// TestRendererDrawsUnderlineStyles checks the vt style reaches the renderer:
// five underlined spaces produce five distinct pixel signatures.
func TestRendererDrawsUnderlineStyles(t *testing.T) {
	s := vt.New(6, 2)
	s.Write([]byte("\x1b[?25l"))
	for _, tc := range underlineStyles {
		switch tc.style {
		case vt.UnderlineNone:
			s.Write([]byte("\x1b[24m "))
		case vt.UnderlineSingle:
			s.Write([]byte("\x1b[4:1m "))
		case vt.UnderlineDouble:
			s.Write([]byte("\x1b[4:2m "))
		case vt.UnderlineCurly:
			s.Write([]byte("\x1b[4:3m "))
		case vt.UnderlineDotted:
			s.Write([]byte("\x1b[4:4m "))
		case vt.UnderlineDashed:
			s.Write([]byte("\x1b[4:5m "))
		}
	}
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()
	r.Draw(s, vt.Damage{Full: true}, View{})

	img := r.Image()
	background := img.RGBAAt(0, ch/2)
	seen := map[string]string{}
	for i, tc := range underlineStyles {
		cell := image.Rect(i*cw, 0, (i+1)*cw, ch)
		var b strings.Builder
		lit := 0
		for y := cell.Min.Y; y < cell.Max.Y; y++ {
			for x := cell.Min.X; x < cell.Max.X; x++ {
				if img.RGBAAt(x, y) != background {
					b.WriteByte('#')
					lit++
				} else {
					b.WriteByte('.')
				}
			}
		}
		if lit == 0 {
			t.Fatalf("%s: cell %d has no underline pixels", tc.name, i)
		}
		sig := b.String()
		if other, ok := seen[sig]; ok {
			t.Fatalf("%s and %s cells are identical", tc.name, other)
		}
		seen[sig] = tc.name
	}
}

func TestRendererSelectionHighlightsCells(t *testing.T) {
	s := vt.New(8, 3)
	s.Write([]byte("\x1b[?25l"))
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()

	r.Draw(s, vt.Damage{Full: true}, View{})
	plainSelected := cellPixel(r.Image(), 2, 1, cw, ch)
	plainOther := cellPixel(r.Image(), 5, 2, cw, ch)

	sel := &selection.Range{
		Anchor: selection.Point{Row: 1, Col: 1},
		Focus:  selection.Point{Row: 1, Col: 3},
	}
	// Damage is empty: the selection change itself must repaint the row.
	r.Draw(s, vt.Damage{}, View{Selection: sel})

	got := cellPixel(r.Image(), 2, 1, cw, ch)
	if got == plainSelected {
		t.Fatal("selected cell was not highlighted")
	}
	want := blendColor(color.NRGBA{R: plainSelected.R, G: plainSelected.G, B: plainSelected.B, A: 255}, selectionAccent)
	if got != (color.RGBA{R: want.R, G: want.G, B: want.B, A: 255}) {
		t.Fatalf("selected pixel = %+v, want blended %+v", got, want)
	}
	if other := cellPixel(r.Image(), 5, 2, cw, ch); other != plainOther {
		t.Fatalf("non-selected cell changed: %+v -> %+v", plainOther, other)
	}

	// Clearing the selection repaints the row back to its normal background.
	r.Draw(s, vt.Damage{}, View{})
	if got := cellPixel(r.Image(), 2, 1, cw, ch); got != plainSelected {
		t.Fatalf("cleared selection pixel = %+v, want %+v", got, plainSelected)
	}
}

func TestRendererSelectionCoversWideCells(t *testing.T) {
	s := vt.New(6, 2)
	s.Write([]byte("\x1b[?25l界"))
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()

	r.Draw(s, vt.Damage{Full: true}, View{})
	plain := cellPixels(r.Image(), cw, ch)

	// The range names only the continuation cell; the whole wide glyph must
	// still highlight.
	sel := &selection.Range{
		Anchor: selection.Point{Row: 0, Col: 1},
		Focus:  selection.Point{Row: 0, Col: 1},
	}
	r.Draw(s, vt.Damage{}, View{Selection: sel})
	if got := cellPixels(r.Image(), cw, ch); bytes.Equal(got, plain) {
		t.Fatal("wide glyph with a selected continuation was not highlighted")
	}
}

func TestRendererSelectionUsesDocumentRows(t *testing.T) {
	s := vt.New(5, 2)
	s.Write([]byte("1\r\n2\r\n3")) // scrollback row 0 is "1"
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()

	view := View{ScrollOffset: 1}
	r.Draw(s, vt.Damage{Full: true}, view)
	plainTop := cellPixel(r.Image(), 3, 0, cw, ch)
	plainBottom := cellPixel(r.Image(), 3, 1, cw, ch)

	// Document row 0 is the oldest scrollback line, shown at viewport row 0.
	sel := &selection.Range{
		Anchor: selection.Point{Row: 0, Col: 2},
		Focus:  selection.Point{Row: 0, Col: 4},
	}
	view.Selection = sel
	r.Draw(s, vt.Damage{}, view)

	if got := cellPixel(r.Image(), 3, 0, cw, ch); got == plainTop {
		t.Fatal("scrollback selection was not highlighted")
	}
	if got := cellPixel(r.Image(), 3, 1, cw, ch); got != plainBottom {
		t.Fatalf("selection leaked into the next row: %+v -> %+v", plainBottom, got)
	}
}

func TestSelectionColorReadableOnLightAndDark(t *testing.T) {
	luma := func(c color.NRGBA) int {
		return (299*int(c.R) + 587*int(c.G) + 114*int(c.B)) / 1000
	}
	light := blendColor(color.NRGBA{R: 255, G: 255, B: 255, A: 255}, selectionAccent)
	dark := blendColor(color.NRGBA{R: 0, G: 0, B: 0, A: 255}, selectionAccent)
	if light == dark {
		t.Fatal("selection blend did not react to the theme background")
	}
	if luma(light) < 170 {
		t.Fatalf("selection over white has luma %d, want a light highlight", luma(light))
	}
	if luma(dark) > 90 {
		t.Fatalf("selection over black has luma %d, want a dark highlight", luma(dark))
	}
}

func asNRGBA(c color.RGBA) color.NRGBA {
	return color.NRGBA(c)
}

func asRGBA(c color.NRGBA) color.RGBA {
	return color.RGBA(c)
}

func TestRendererSearchHighlightsCells(t *testing.T) {
	s := vt.New(8, 3)
	s.Write([]byte("\x1b[?25l"))
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()

	r.Draw(s, vt.Damage{Full: true}, View{})
	plainMatch := cellPixel(r.Image(), 2, 0, cw, ch)
	plainOther := cellPixel(r.Image(), 5, 2, cw, ch)

	search := []selection.Range{{
		Anchor: selection.Point{Row: 0, Col: 1},
		Focus:  selection.Point{Row: 0, Col: 3},
	}}
	// An empty damage list: the search highlight itself repaints the row.
	r.Draw(s, vt.Damage{}, View{Search: search})

	got := cellPixel(r.Image(), 2, 0, cw, ch)
	want := blendColorAlpha(asNRGBA(plainMatch), searchAccent, searchAlpha)
	if got != asRGBA(want) {
		t.Fatalf("search pixel = %+v, want %+v", got, want)
	}
	if other := cellPixel(r.Image(), 5, 2, cw, ch); other != plainOther {
		t.Fatalf("unmatched cell changed: %+v -> %+v", plainOther, other)
	}

	// Clearing the search repaints the row back to its normal background.
	r.Draw(s, vt.Damage{}, View{})
	if got := cellPixel(r.Image(), 2, 0, cw, ch); got != plainMatch {
		t.Fatalf("cleared search pixel = %+v, want %+v", got, plainMatch)
	}
}

func TestRendererSearchCurrentDiffersFromOrdinary(t *testing.T) {
	s := vt.New(8, 2)
	s.Write([]byte("\x1b[?25l"))
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()

	r.Draw(s, vt.Damage{Full: true}, View{})
	plain := cellPixel(r.Image(), 2, 0, cw, ch)

	search := []selection.Range{{
		Anchor: selection.Point{Row: 0, Col: 1},
		Focus:  selection.Point{Row: 0, Col: 3},
	}}
	r.Draw(s, vt.Damage{}, View{Search: search})
	ordinary := cellPixel(r.Image(), 2, 0, cw, ch)

	r.Draw(s, vt.Damage{}, View{Search: search, SearchCurrent: &search[0]})
	current := cellPixel(r.Image(), 2, 0, cw, ch)
	if current == ordinary {
		t.Fatalf("current match did not differ from ordinary: %+v", current)
	}
	want := blendColorAlpha(asNRGBA(plain), searchCurrentAccent, searchCurrentAlpha)
	if current != asRGBA(want) {
		t.Fatalf("current match pixel = %+v, want %+v", current, want)
	}
}

func TestRendererSelectionColorOverride(t *testing.T) {
	s := vt.New(8, 2)
	s.Write([]byte("\x1b[?25l"))
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()

	r.Draw(s, vt.Damage{Full: true}, View{})
	plain := cellPixel(r.Image(), 2, 0, cw, ch)

	sel := &selection.Range{
		Anchor: selection.Point{Row: 0, Col: 1},
		Focus:  selection.Point{Row: 0, Col: 3},
	}
	theme := color.NRGBA{R: 0xc0, G: 0x20, B: 0x40, A: 255}
	r.Draw(s, vt.Damage{}, View{Selection: sel, SelectionColor: theme})

	got := cellPixel(r.Image(), 2, 0, cw, ch)
	want := blendColorAlpha(asNRGBA(plain), theme, selectionAlpha)
	if got != asRGBA(want) {
		t.Fatalf("themed selection pixel = %+v, want %+v", got, want)
	}

	// A zero alpha keeps the built-in accent.
	r.Draw(s, vt.Damage{}, View{Selection: sel, SelectionColor: color.NRGBA{}})
	fallback := cellPixel(r.Image(), 2, 0, cw, ch)
	wantFallback := blendColorAlpha(asNRGBA(plain), selectionAccent, selectionAlpha)
	if fallback != asRGBA(wantFallback) {
		t.Fatalf("fallback selection pixel = %+v, want %+v", fallback, wantFallback)
	}
}

func TestRendererSearchWideCellHighlightsBothColumns(t *testing.T) {
	s := vt.New(6, 2)
	s.Write([]byte("\x1b[?25l界"))
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()

	r.Draw(s, vt.Damage{Full: true}, View{})
	plain := cellPixels(r.Image(), cw, ch)

	// The range names only the continuation cell; the wide glyph must still
	// highlight as a whole.
	search := []selection.Range{{
		Anchor: selection.Point{Row: 0, Col: 1},
		Focus:  selection.Point{Row: 0, Col: 1},
	}}
	r.Draw(s, vt.Damage{}, View{Search: search})
	if got := cellPixels(r.Image(), cw, ch); bytes.Equal(got, plain) {
		t.Fatal("wide glyph with a matched continuation was not highlighted")
	}
}

func TestRendererSearchEmptyAndOutOfRangeNoPanic(t *testing.T) {
	s := vt.New(6, 2)
	r, _, _ := testRenderer(t, s, 16)
	defer r.Close()

	r.Draw(s, vt.Damage{Full: true}, View{})
	r.Draw(s, vt.Damage{}, View{Search: []selection.Range{}})
	r.Draw(s, vt.Damage{}, View{
		Search: []selection.Range{{
			Anchor: selection.Point{Row: -4, Col: -2},
			Focus:  selection.Point{Row: 99, Col: 99},
		}},
		SearchCurrent: &selection.Range{
			Anchor: selection.Point{Row: 99, Col: 99},
			Focus:  selection.Point{Row: 99, Col: 99},
		},
	})
}

func TestRendererSearchDamageWhenScrolling(t *testing.T) {
	s := vt.New(5, 2)
	s.Write([]byte("\x1b[?25l1\r\n2\r\n3")) // scrollback row 0 is "1"; screen is "2","3"
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()

	// Baseline pixels for both viewport positions. Column 3 is blank in every
	// row here, so the center pixel is pure background.
	r.Draw(s, vt.Damage{Full: true}, View{ScrollOffset: 0})
	plainTop0 := cellPixel(r.Image(), 3, 0, cw, ch)
	plainBottom0 := cellPixel(r.Image(), 3, 1, cw, ch)
	r.Draw(s, vt.Damage{Full: true}, View{ScrollOffset: 1})
	plainTop1 := cellPixel(r.Image(), 3, 0, cw, ch)
	plainBottom1 := cellPixel(r.Image(), 3, 1, cw, ch)

	// Document row 1 is the screen's first row ("2"), highlighted at offset 0.
	search := []selection.Range{{
		Anchor: selection.Point{Row: 1, Col: 3},
		Focus:  selection.Point{Row: 1, Col: 3},
	}}
	r.Draw(s, vt.Damage{}, View{ScrollOffset: 0, Search: search})
	if got := cellPixel(r.Image(), 3, 0, cw, ch); got == plainTop0 {
		t.Fatal("search match was not highlighted at offset 0")
	}
	if got := cellPixel(r.Image(), 3, 1, cw, ch); got != plainBottom0 {
		t.Fatalf("search leaked to the next row: %+v -> %+v", plainBottom0, got)
	}

	// Scrolling one line with empty terminal damage must repaint both the row
	// the match left (now the scrollback line) and the row it entered.
	r.Draw(s, vt.Damage{}, View{ScrollOffset: 1, Search: search})
	if got := cellPixel(r.Image(), 3, 0, cw, ch); got != plainTop1 {
		t.Fatalf("row the match left = %+v, want plain %+v", got, plainTop1)
	}
	if got := cellPixel(r.Image(), 3, 1, cw, ch); got == plainBottom1 {
		t.Fatal("row the match entered was not highlighted after scrolling")
	}
}

func TestRendererSearchDamageWhenMatchMoves(t *testing.T) {
	s := vt.New(10, 2)
	s.Write([]byte("\x1b[?25l"))
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()

	r.Draw(s, vt.Damage{Full: true}, View{})
	plain := cellPixel(r.Image(), 1, 0, cw, ch)

	first := []selection.Range{{
		Anchor: selection.Point{Row: 0, Col: 1},
		Focus:  selection.Point{Row: 0, Col: 1},
	}}
	r.Draw(s, vt.Damage{}, View{Search: first})
	if got := cellPixel(r.Image(), 1, 0, cw, ch); got == plain {
		t.Fatal("first match was not highlighted")
	}

	second := []selection.Range{{
		Anchor: selection.Point{Row: 0, Col: 6},
		Focus:  selection.Point{Row: 0, Col: 6},
	}}
	r.Draw(s, vt.Damage{}, View{Search: second})
	if got := cellPixel(r.Image(), 1, 0, cw, ch); got != plain {
		t.Fatalf("old match cell = %+v, want plain %+v", got, plain)
	}
	if got := cellPixel(r.Image(), 6, 0, cw, ch); got == plain {
		t.Fatal("new match cell was not highlighted")
	}
}

func TestRendererDrawsInlineImages(t *testing.T) {
	s := vt.New(4, 2)
	s.Write([]byte("\x1b[?25l"))
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()

	src := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			src.SetNRGBA(x, y, color.NRGBA{R: 250, G: 20, B: 30, A: 255})
		}
	}
	view := View{Images: []Image{{
		ID: 1, Row: 0, Col: 1, Width: cw, Height: ch, Src: src,
	}}}
	r.Draw(s, vt.Damage{Full: true}, view)

	got := r.Image().RGBAAt(cw+cw/2, ch/2)
	if got.R < 200 || got.G > 60 || got.B > 60 || got.A != 255 {
		t.Fatalf("image pixel = %#v, want red", got)
	}
	// A later full frame without the image restores the cell background.
	r.Draw(s, vt.Damage{Full: true}, View{})
	got = r.Image().RGBAAt(cw+cw/2, ch/2)
	if got.R > 100 && got.G < 60 {
		t.Fatalf("image survived after removal: %#v", got)
	}
}

// TestRendererUniformCacheCap proves the solid-color cache is bounded, so a
// truecolor stream cannot grow it without limit.
func TestRendererUniformCacheCap(t *testing.T) {
	r, err := New(16)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for i := 0; i < maxUniforms+64; i++ {
		r.uniform(color.NRGBA{R: uint8(i), G: uint8(i >> 8), B: uint8(i >> 16), A: 255})
	}
	if len(r.uniforms) > maxUniforms {
		t.Fatalf("uniform cache = %d entries, cap is %d", len(r.uniforms), maxUniforms)
	}
}

// TestRendererImageCacheLRU checks the byte budget and LRU eviction order for
// scaled inline images.
func TestRendererImageCacheLRU(t *testing.T) {
	r, err := New(16)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	const entryBytes = 4 * 4 * 4 // a 4x4 RGBA copy
	r.imageLimit = 3 * entryBytes
	src := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	place := func(id uint32) {
		r.scaledImage(Image{ID: id, Src: src}, 4, 4)
	}
	place(1)
	place(2)
	place(3)
	// Touch 1 so 2 becomes the least recently used entry.
	place(1)
	place(4)

	key := func(id uint32) scaledImageKey { return scaledImageKey{id: id, width: 4, height: 4} }
	if _, ok := r.imageCache[key(1)]; !ok {
		t.Fatal("recently used image was evicted")
	}
	if _, ok := r.imageCache[key(2)]; ok {
		t.Fatal("least recently used image survived eviction")
	}
	if r.imageBytes > r.imageLimit {
		t.Fatalf("cache bytes = %d, limit %d", r.imageBytes, r.imageLimit)
	}
	if len(r.imageCache) > maxScaledImages {
		t.Fatalf("cache entries = %d", len(r.imageCache))
	}
}

// TestRendererImageCacheOversizedEntry proves an entry larger than the whole
// budget is not retained (but is still returned to the caller).
func TestRendererImageCacheOversizedEntry(t *testing.T) {
	r, err := New(16)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.imageLimit = 8
	src := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	if got := r.scaledImage(Image{ID: 1, Src: src}, 4, 4); got == nil {
		t.Fatal("scaledImage returned nil")
	}
	if len(r.imageCache) != 0 || r.imageBytes != 0 {
		t.Fatalf("oversized entry retained: entries=%d bytes=%d", len(r.imageCache), r.imageBytes)
	}
}

// TestRendererPrunesScaledImages checks that placements removed from the view
// release their cached scaled copy instead of lingering until LRU turnover.
func TestRendererPrunesScaledImages(t *testing.T) {
	s := vt.New(4, 2)
	s.Write([]byte("\x1b[?25l"))
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()

	src := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	view := View{Images: []Image{{ID: 7, Row: 0, Col: 0, Width: cw, Height: ch, Src: src}}}
	r.Draw(s, vt.Damage{Full: true}, view)
	if len(r.imageCache) != 1 {
		t.Fatalf("image cache entries = %d, want 1", len(r.imageCache))
	}
	r.Draw(s, vt.Damage{Full: true}, View{})
	if len(r.imageCache) != 0 || r.imageBytes != 0 {
		t.Fatalf("removed placement still cached: entries=%d bytes=%d", len(r.imageCache), r.imageBytes)
	}
}

// imageTestScreen is a minimal ScreenSource for renderer tests that need cells
// the vt parser cannot produce directly, such as kitty Unicode placeholders.
type imageTestScreen struct {
	lines [][]vt.Cell
}

func (s *imageTestScreen) Size() (cols, rows int) { return len(s.lines[0]), len(s.lines) }

func (s *imageTestScreen) ScrollbackLen() int { return 0 }

func (s *imageTestScreen) Cursor() vt.Cursor { return vt.Cursor{} }

func (s *imageTestScreen) DefaultColors() (fg, bg, cursor vt.Color) {
	return vt.RGBColor(230, 230, 230), vt.RGBColor(0, 0, 0), vt.RGBColor(255, 255, 255)
}

func (s *imageTestScreen) ReverseVideo() bool { return false }

func (s *imageTestScreen) PaletteColor(uint8) vt.Color { return vt.RGBColor(0, 0, 0) }

func (s *imageTestScreen) ScrollbackRow(int) []vt.Cell { return nil }

func (s *imageTestScreen) Row(y int) []vt.Cell {
	if y < 0 || y >= len(s.lines) {
		return nil
	}
	return s.lines[y]
}

func (s *imageTestScreen) CellText(c vt.Cell) string {
	if c.Image != 0 {
		return ""
	}
	if c.Rune == 0 {
		return " "
	}
	return string(c.Rune)
}

// TestRendererVirtualImageCacheReused proves a placeholder-only view keeps its
// scaled virtual canvas across frames and releases it when the placement is
// deleted, instead of rescaling and reallocating the whole canvas every frame.
func TestRendererVirtualImageCacheReused(t *testing.T) {
	s := &imageTestScreen{lines: [][]vt.Cell{make([]vt.Cell, 4), make([]vt.Cell, 4)}}
	for y := range s.lines {
		for x := range s.lines[y] {
			s.lines[y][x] = vt.Cell{Rune: ' ', Width: 1}
		}
	}
	s.lines[0][0] = vt.Cell{Width: 1, Image: 42, Placement: 3, ImageRow: 0, ImageCol: 0}

	r, err := New(16)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	cellW, cellH := r.CellSize()
	r.Resize(4*cellW, 2*cellH)

	src := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			src.SetNRGBA(x, y, color.NRGBA{R: 30, G: 200, B: 70, A: 255})
		}
	}
	view := View{VirtualImages: []VirtualImage{{
		ID: 42, PlacementID: 3, Src: src, Cols: 2, Rows: 1,
	}}}
	key := scaledImageKey{id: 42, placementID: 3, virtual: true, width: 2 * cellW, height: cellH}

	r.Draw(s, vt.Damage{Full: true}, view)
	elem, ok := r.imageCache[key]
	if !ok {
		t.Fatalf("virtual scaled image not cached; entries=%d", len(r.imageCache))
	}
	first := elem.Value.(*scaledImageEntry).img

	r.Draw(s, vt.Damage{Full: true}, view)
	elem, ok = r.imageCache[key]
	if !ok {
		t.Fatal("virtual scaled image was pruned while still in the view")
	}
	if got := elem.Value.(*scaledImageEntry).img; got != first {
		t.Fatal("virtual scaled image was rescaled on the second frame")
	}

	// Deleting the virtual placement prunes its canvas even though the
	// placeholder cell is still present in the grid.
	r.Draw(s, vt.Damage{Full: true}, View{})
	if len(r.imageCache) != 0 || r.imageBytes != 0 {
		t.Fatalf("deleted virtual placement still cached: entries=%d bytes=%d", len(r.imageCache), r.imageBytes)
	}
}

// TestRendererTransparentImageNoAlphaAccumulation proves a translucent image is
// composited only on rows repainted this frame: partial frames on unrelated
// rows must not re-blend it into pixels that are already final.
func TestRendererTransparentImageNoAlphaAccumulation(t *testing.T) {
	s := vt.New(6, 4)
	s.Write([]byte("\x1b[?25l"))
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()

	src := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			src.SetNRGBA(x, y, color.NRGBA{R: 255, G: 0, B: 0, A: 96})
		}
	}
	view := View{Images: []Image{{
		ID: 1, Row: 0, Col: 0, Width: 2 * cw, Height: 2 * ch, Src: src,
	}}}
	r.Draw(s, vt.Damage{Full: true}, view)
	beforeTop := r.Image().RGBAAt(cw/2, ch/2)
	beforeBottom := r.Image().RGBAAt(cw/2, ch+ch/2)

	// Repeated partial frames that repaint an unrelated row must leave the
	// image rows byte-identical. With the old unconditional composite each
	// frame would blend another 96/255 of red into them.
	for i := 0; i < 8; i++ {
		r.Draw(s, vt.Damage{Rows: []int{3}}, view)
	}
	if got := r.Image().RGBAAt(cw/2, ch/2); got != beforeTop {
		t.Fatalf("undamaged image row changed: got %#v, want %#v", got, beforeTop)
	}
	if got := r.Image().RGBAAt(cw/2, ch+ch/2); got != beforeBottom {
		t.Fatalf("undamaged image row changed: got %#v, want %#v", got, beforeBottom)
	}

	// Damaging a row under the image clears and repaints it. The same image
	// band must be restored, not left as a background hole.
	r.Draw(s, vt.Damage{Rows: []int{1}}, view)
	if got := r.Image().RGBAAt(cw/2, ch+ch/2); got != beforeBottom {
		t.Fatalf("image band was not restored on its damaged row: got %#v, want %#v", got, beforeBottom)
	}
	if got := r.Image().RGBAAt(cw/2, ch/2); got != beforeTop {
		t.Fatalf("undamaged image row changed by another row's damage: got %#v, want %#v", got, beforeTop)
	}
}

// TestRendererOversizedVirtualCell proves a virtual placement larger than
// maxVirtualImagePixels is drawn one cell at a time from its source rather than
// by allocating the full scaled canvas.
func TestRendererOversizedVirtualCell(t *testing.T) {
	r, err := New(16)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	cellW, cellH := r.CellSize()
	r.Resize(cellW, cellH)

	src := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	src.SetNRGBA(0, 0, color.NRGBA{R: 250, G: 40, B: 20, A: 255})
	v := VirtualImage{ID: 9, Src: src, Cols: 1000, Rows: 500}
	if int64(v.Cols)*int64(cellW)*int64(v.Rows)*int64(cellH) <= maxVirtualImagePixels {
		t.Fatalf("test placement does not exceed the cap: %dx%d cells", v.Cols, v.Rows)
	}

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	start := time.Now()
	r.drawVirtualCell(v, 0, 0, image.Rect(0, 0, cellW, cellH))
	elapsed := time.Since(start)
	runtime.ReadMemStats(&after)
	if elapsed > 2*time.Second {
		t.Fatalf("oversized virtual cell took %v", elapsed)
	}
	if delta := after.TotalAlloc - before.TotalAlloc; delta > 32<<20 {
		t.Fatalf("oversized virtual cell allocated %d bytes, want a cell-sized buffer", delta)
	}
	if len(r.imageCache) != 0 {
		t.Fatalf("oversized virtual image was cached: entries=%d", len(r.imageCache))
	}
	if r.virtualScratch == nil || r.virtualScratch.Bounds().Dx() != cellW || r.virtualScratch.Bounds().Dy() != cellH {
		t.Fatalf("scratch buffer = %v, want %dx%d", r.virtualScratch, cellW, cellH)
	}
	got := r.Image().RGBAAt(cellW/2, cellH/2)
	if got.R < 240 || got.G > 60 || got.B > 40 || got.A != 255 {
		t.Fatalf("virtual cell pixel = %#v, want the source color", got)
	}
}

// TestRendererViewportDamageRowsWhileScrolled proves damage rows from a
// scrolled-back view are viewport rows: a partial frame repaints the live
// screen's first row at viewport row offset+0.
func TestRendererViewportDamageRowsWhileScrolled(t *testing.T) {
	s := vt.New(5, 3)
	s.Write([]byte("\x1b[?25l1\r\n2\r\n3\r\n4")) // scrollback "1"; screen "2","3","4"
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()

	r.Draw(s, vt.Damage{Full: true}, View{ScrollOffset: 1})
	before := pixelRow(r.Image(), 1, cw, ch)

	// Overwrite the live screen's first row (document row 1, viewport row 1).
	s.Write([]byte("\x1b[1;1HZ"))
	r.Draw(s, vt.Damage{Rows: []int{1}}, View{ScrollOffset: 1})
	after := pixelRow(r.Image(), 1, cw, ch)
	if bytes.Equal(before, after) {
		t.Fatal("viewport row was not repainted by mapped damage")
	}
}

func TestRendererUnderlinesHyperlinks(t *testing.T) {
	linked := vt.New(4, 2)
	linked.Write([]byte("\x1b[?25l\x1b]8;;https://example.com\x07X\x1b]8;;\x07"))
	plain := vt.New(4, 2)
	plain.Write([]byte("\x1b[?25lX"))

	r, cw, ch := testRenderer(t, linked, 16)
	defer r.Close()
	r.Draw(linked, vt.Damage{Full: true}, View{})
	linkPixel := r.Image().RGBAAt(cw/2, ch-2)

	r.Draw(plain, vt.Damage{Full: true}, View{})
	plainPixel := r.Image().RGBAAt(cw/2, ch-2)
	if linkPixel.R < 120 || linkPixel.G < 120 || linkPixel.B < 120 {
		t.Fatalf("link underline pixel = %#v, want bright foreground", linkPixel)
	}
	if linkPixel == plainPixel {
		t.Fatalf("underline pixel equals plain cell: %#v", linkPixel)
	}
}

// TestBlockCursorOpaqueOverTransparentBackground pins the invariant that the
// cursor stays opaque when a window background image is active: the block
// cursor must composite against the theme background, not stay translucent.
func TestBlockCursorOpaqueOverTransparentBackground(t *testing.T) {
	s := vt.New(3, 1)
	s.Write([]byte("X"))
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()

	view := View{TransparentBackground: true, CursorOn: true}
	r.Draw(s, vt.Damage{Full: true}, view)
	// After "X" the cursor rests on column 1.
	got := r.Image().RGBAAt(cw+cw/2, ch/2)
	if got.A != 255 {
		t.Fatalf("block cursor alpha = %d, want 255", got.A)
	}
	// A neighboring untouched cell stays transparent.
	if other := r.Image().RGBAAt(2*cw+cw/2, ch/2); other.A != 0 {
		t.Fatalf("default cell alpha = %d, want 0", other.A)
	}
}

// TestGlyphMaskByteBudget pins that the glyph mask cache evicts by bytes, not
// just entry count, and refuses to cache a single oversized mask.
func TestGlyphMaskByteBudget(t *testing.T) {
	r, err := New(16)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	r.glyphLimit = 1024
	mask := image.NewAlpha(image.Rect(0, 0, 32, 16)) // 512 bytes
	for i := 0; i < 8; i++ {
		r.putGlyph(glyphKey{r: rune('a' + i)}, mask)
	}
	if r.glyphBytes > r.glyphLimit {
		t.Fatalf("glyph bytes = %d, limit %d", r.glyphBytes, r.glyphLimit)
	}
	if len(r.glyphs) > 2 {
		t.Fatalf("cached %d masks of 512 bytes in a 1024-byte budget", len(r.glyphs))
	}

	// A mask larger than the whole budget is drawn but not retained.
	clear(r.glyphs)
	clear(r.glyphElems)
	r.glyphLRU.Init()
	r.glyphBytes = 0
	r.putGlyph(glyphKey{r: 'Z'}, image.NewAlpha(image.Rect(0, 0, 64, 64)))
	if len(r.glyphs) != 0 || r.glyphBytes != 0 {
		t.Fatalf("oversized glyph mask retained: entries=%d bytes=%d", len(r.glyphs), r.glyphBytes)
	}
}

// TestLigatureMaskByteBudget pins that cached run masks are bounded by total
// bytes, not only by entry count.
func TestLigatureMaskByteBudget(t *testing.T) {
	r, err := NewWithOptions(Options{FontPx: 16, Ligatures: true})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if r.lig == nil {
		t.Fatal("ligature state missing")
	}
	var buf sfnt.Buffer
	gid, err := r.lig.sfnt.GlyphIndex(&buf, 'M')
	if err != nil {
		t.Fatal(err)
	}
	sr := shapedRun{glyphs: []ligatureGlyph{{gid: gid}}}

	// No mask fits the budget: nothing is cached.
	r.lig.maskLimit = 1
	for i := 0; i < 4; i++ {
		if r.ligatureMask(strings.Repeat("x", i+2), sr) == nil {
			t.Fatalf("run %d produced no mask", i)
		}
	}
	if len(r.lig.masks) != 0 || r.lig.maskBytes != 0 {
		t.Fatalf("oversized run masks cached: entries=%d bytes=%d", len(r.lig.masks), r.lig.maskBytes)
	}

	// A budget fitting two masks keeps the total bounded.
	r.lig.maskLimit = 2 * len(r.ligatureMask("yy", sr).Pix)
	for i := 0; i < 6; i++ {
		r.ligatureMask(strings.Repeat("a", i+2), sr)
	}
	if r.lig.maskBytes > r.lig.maskLimit {
		t.Fatalf("ligature mask bytes = %d, limit %d", r.lig.maskBytes, r.lig.maskLimit)
	}
	if len(r.lig.masks) > 2 {
		t.Fatalf("cached %d run masks over a two-mask budget", len(r.lig.masks))
	}
}

// TestScaledImageNativeSourceNotCopied pins that a non-RGBA source already at
// its display size is drawn directly, with no cached full-size copy.
func TestScaledImageNativeSourceNotCopied(t *testing.T) {
	r, err := New(16)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	src := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	got := r.scaledImage(Image{ID: 9, Src: src}, 4, 4)
	if got != image.Image(src) {
		t.Fatalf("native-size NRGBA was copied instead of drawn directly")
	}
	if len(r.imageCache) != 0 || r.imageBytes != 0 {
		t.Fatalf("native-size source retained: entries=%d bytes=%d", len(r.imageCache), r.imageBytes)
	}
}
