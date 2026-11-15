package render

import (
	"bytes"
	"image"
	"image/color"
	"testing"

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
