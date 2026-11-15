package render

import (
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

	r.Draw(s, vt.Damage{Full: true})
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

	r.Draw(s, vt.Damage{Full: true})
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
	r.Draw(s, vt.Damage{Full: true})
}

func TestRendererSmallFont(t *testing.T) {
	s := vt.New(5, 2)
	r, cw, ch := testRenderer(t, s, 12)
	defer r.Close()
	if cw <= 0 || ch <= 0 {
		t.Fatalf("cell size = %dx%d", cw, ch)
	}
	r.Draw(s, vt.Damage{Full: true})
}

func TestRendererResizeRepaints(t *testing.T) {
	s := vt.New(4, 2)
	r, cw, ch := testRenderer(t, s, 16)
	defer r.Close()
	r.Draw(s, vt.Damage{Full: true})

	r.Resize(cw*10, ch*5)
	r.Draw(s, vt.Damage{})
	img := r.Image()
	if got := img.RGBAAt(img.Bounds().Dx()-1, img.Bounds().Dy()-1); got.A != 255 {
		t.Fatalf("resized corner alpha = %d", got.A)
	}
}
