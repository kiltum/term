package icon

import (
	"bytes"
	"image/png"
	"testing"
)

func TestEmbeddedPNG(t *testing.T) {
	if len(PNG) == 0 {
		t.Fatal("embedded PNG is empty")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(PNG))
	if err != nil {
		t.Fatalf("embedded PNG does not decode: %v", err)
	}
	if cfg.Width != 512 || cfg.Height != 512 {
		t.Fatalf("embedded PNG is %dx%d, want 512x512", cfg.Width, cfg.Height)
	}
}

// TestEmbeddedPNGHasDockMargin guards the macOS icon grid. Edge-to-edge art
// makes the Dock icon look larger than its neighbours; the plate must sit on a
// transparent canvas with a clear margin.
func TestEmbeddedPNGHasDockMargin(t *testing.T) {
	img, err := png.Decode(bytes.NewReader(PNG))
	if err != nil {
		t.Fatalf("embedded PNG does not decode: %v", err)
	}
	b := img.Bounds()
	edge := func(x, y int) uint32 {
		_, _, _, a := img.At(x, y).RGBA()
		return a
	}
	if edge(b.Min.X, b.Min.Y+b.Dy()/2) != 0 || edge(b.Min.X+b.Dx()/2, b.Min.Y) != 0 {
		t.Fatal("icon artwork reaches the canvas edge; the Dock will render it too large")
	}
	if edge(b.Min.X+b.Dx()/2, b.Min.Y+b.Dy()/2) == 0 {
		t.Fatal("icon center is transparent")
	}
}
