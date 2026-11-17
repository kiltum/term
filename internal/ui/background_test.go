package ui

import (
	"image"
	"image/color"
	"testing"
)

func solid(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func TestScaleBackgroundFits(t *testing.T) {
	red := color.RGBA{R: 255, A: 255}
	blue := color.RGBA{B: 255, A: 255}
	src := image.NewRGBA(image.Rect(0, 0, 2, 1))
	src.SetRGBA(0, 0, red)
	src.SetRGBA(1, 0, blue)

	cover := scaleBackground(src, "cover", 2, 2, 255)
	if got := cover.RGBAAt(0, 0); got != red {
		t.Fatalf("cover top-left = %+v, want red", got)
	}
	if got := cover.RGBAAt(1, 1); got != red {
		t.Fatalf("cover bottom-right = %+v, want the centered crop (red)", got)
	}

	contain := scaleBackground(src, "contain", 2, 2, 255)
	if got := contain.RGBAAt(0, 0); got != red {
		t.Fatalf("contain top-left = %+v, want red", got)
	}
	if got := contain.RGBAAt(0, 1); got.A != 0 {
		t.Fatalf("contain letterbox alpha = %d, want 0", got.A)
	}

	stretch := scaleBackground(src, "stretch", 4, 2, 255)
	if got := stretch.RGBAAt(0, 0); got != red || stretch.RGBAAt(3, 0) != blue {
		t.Fatalf("stretch corners = %+v / %+v", stretch.RGBAAt(0, 0), stretch.RGBAAt(3, 0))
	}

	tile := scaleBackground(solid(1, 1, red), "tile", 3, 2, 255)
	for y := 0; y < 2; y++ {
		for x := 0; x < 3; x++ {
			if got := tile.RGBAAt(x, y); got != red {
				t.Fatalf("tile(%d,%d) = %+v, want red", x, y, got)
			}
		}
	}
}

func TestScaleBackgroundOpacityIsPremultiplied(t *testing.T) {
	src := solid(1, 1, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	img := scaleBackground(src, "stretch", 1, 1, 128)
	got := img.RGBAAt(0, 0)
	if got.A != 128 || got.R != 128 || got.G != 128 || got.B != 128 {
		t.Fatalf("opacity pixel = %+v, want premultiplied 128 white", got)
	}
}
