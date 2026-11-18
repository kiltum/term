package render

import (
	"image"
	"image/color"

	"github.com/kiltum/term/vt"
)

const (
	selectionAlpha     = 96
	searchAlpha        = 110
	searchCurrentAlpha = 160
)

// selectionAccent is blended over a selected cell's background. A single fixed
// translucent blue stays readable with both light and dark themes; the UI can
// override it with View.SelectionColor.
var selectionAccent = color.NRGBA{R: 0x3b, G: 0x82, B: 0xf6, A: 255}

// Search highlights are fixed translucent ambers: ordinary matches are dimmer,
// the focused match is stronger and more orange so it stands out.
var (
	searchAccent        = color.NRGBA{R: 0xff, G: 0xc1, B: 0x07, A: 255}
	searchCurrentAccent = color.NRGBA{R: 0xff, G: 0x8c, B: 0x00, A: 255}
)

const (
	// maxUniforms bounds the solid-color cache. Truecolor output can produce an
	// unbounded number of distinct colors; when the cap is reached the cache is
	// dropped rather than growing without limit.
	maxUniforms = 4096
)

// blendColor blends src over dst with the fixed selection alpha.
func blendColor(dst, src color.NRGBA) color.NRGBA {
	return blendColorAlpha(dst, src, selectionAlpha)
}

// blendColorAlpha blends src over dst with the given alpha.
func blendColorAlpha(dst, src color.NRGBA, alpha uint8) color.NRGBA {
	a := uint32(alpha)
	inv := 255 - a
	return color.NRGBA{
		R: uint8((uint32(src.R)*a + uint32(dst.R)*inv) / 255),
		G: uint8((uint32(src.G)*a + uint32(dst.G)*inv) / 255),
		B: uint8((uint32(src.B)*a + uint32(dst.B)*inv) / 255),
		A: 255,
	}
}

func (r *Renderer) uniform(c color.NRGBA) *image.Uniform {
	if u, ok := r.uniforms[c]; ok {
		return u
	}
	if len(r.uniforms) >= maxUniforms {
		clear(r.uniforms)
	}
	u := image.NewUniform(c)
	r.uniforms[c] = u
	return u
}

func resolve(s ScreenSource, c, def vt.Color) color.NRGBA {
	if c.Mode == vt.ColorDefault {
		c = def
	}
	switch c.Mode {
	case vt.ColorDefault:
		return color.NRGBA{A: 255}
	case vt.ColorIndexed:
		return toNRGBA(s.PaletteColor(c.Index()))
	case vt.ColorRGB:
		return toNRGBA(c)
	}
	return color.NRGBA{A: 255}
}

func toNRGBA(c vt.Color) color.NRGBA {
	return color.NRGBA{R: c.R, G: c.G, B: c.B, A: 255}
}

func fillRect(dst *image.RGBA, rect image.Rectangle, c color.NRGBA) {
	rect = rect.Intersect(dst.Bounds())
	if rect.Empty() {
		return
	}
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		i := dst.PixOffset(rect.Min.X, y)
		for x := rect.Min.X; x < rect.Max.X; x++ {
			dst.Pix[i] = c.R
			dst.Pix[i+1] = c.G
			dst.Pix[i+2] = c.B
			dst.Pix[i+3] = c.A
			i += 4
		}
	}
}

// flattenRect composites existing translucent pixels onto an opaque base,
// preserving what they show (glyphs) while forcing alpha to 255.
func flattenRect(dst *image.RGBA, rect image.Rectangle, base color.NRGBA) {
	rect = rect.Intersect(dst.Bounds())
	if rect.Empty() {
		return
	}
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		i := dst.PixOffset(rect.Min.X, y)
		for x := rect.Min.X; x < rect.Max.X; x++ {
			a := uint32(dst.Pix[i+3])
			inv := 255 - a
			dst.Pix[i] = uint8((uint32(dst.Pix[i])*a + uint32(base.R)*inv) / 255)
			dst.Pix[i+1] = uint8((uint32(dst.Pix[i+1])*a + uint32(base.G)*inv) / 255)
			dst.Pix[i+2] = uint8((uint32(dst.Pix[i+2])*a + uint32(base.B)*inv) / 255)
			dst.Pix[i+3] = 255
			i += 4
		}
	}
}

// blendRect composites c over dst with the given alpha. Pixels are
// premultiplied RGBA, so a translucent tint over a transparent (background
// image) cell produces a translucent result instead of keeping alpha zero.
func blendRect(dst *image.RGBA, rect image.Rectangle, c color.NRGBA, alpha uint8) {
	rect = rect.Intersect(dst.Bounds())
	if rect.Empty() {
		return
	}
	a := uint32(alpha)
	inv := 255 - a
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		i := dst.PixOffset(rect.Min.X, y)
		for x := rect.Min.X; x < rect.Max.X; x++ {
			dst.Pix[i] = uint8((uint32(c.R)*a + uint32(dst.Pix[i])*inv) / 255)
			dst.Pix[i+1] = uint8((uint32(c.G)*a + uint32(dst.Pix[i+1])*inv) / 255)
			dst.Pix[i+2] = uint8((uint32(c.B)*a + uint32(dst.Pix[i+2])*inv) / 255)
			dst.Pix[i+3] = uint8(a + uint32(dst.Pix[i+3])*inv/255)
			i += 4
		}
	}
}
