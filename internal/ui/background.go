package ui

import (
	"image"
	"image/draw"
	"math"
	"strings"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	xdraw "golang.org/x/image/draw"
)

// Background is a decoded window background image. The image is scaled to the
// window content area with Fit ("cover", "contain", "stretch" or "tile") and
// composited at Opacity. ID distinguishes successive images so the scaled
// cache is invalidated after a reload even when the dimensions match.
type Background struct {
	Src     image.Image
	Fit     string
	Opacity float32
	ID      uint64
}

// bgCacheKey identifies a scaled background for the current content size.
type bgCacheKey struct {
	id      uint64
	w, h    int
	fit     string
	opacity uint8
}

// paintBackground paints the configured window background image behind the
// panes. The image covers the whole content rectangle, including the padding
// inset, so padding shows the image rather than a separate border color.
func (a *appState) paintBackground(gtx layout.Context, content image.Rectangle) {
	bg := a.opts.Background
	if bg == nil || bg.Src == nil || content.Empty() {
		return
	}
	w, h := content.Dx(), content.Dy()
	key := bgCacheKey{
		id:      bg.ID,
		w:       w,
		h:       h,
		fit:     normalizeFit(bg.Fit),
		opacity: opacityByte(bg.Opacity),
	}
	if a.bgCache == nil || a.bgKey != key {
		a.bgCache = scaleBackground(bg.Src, key.fit, w, h, key.opacity)
		a.bgKey = key
	}
	if a.bgCache == nil {
		return
	}
	stack := op.Offset(content.Min).Push(gtx.Ops)
	paint.NewImageOp(a.bgCache).Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	stack.Pop()
}

func normalizeFit(fit string) string {
	switch strings.ToLower(strings.TrimSpace(fit)) {
	case "contain", "stretch", "tile":
		return strings.ToLower(strings.TrimSpace(fit))
	default:
		return "cover"
	}
}

func opacityByte(opacity float32) uint8 {
	switch {
	case opacity <= 0:
		return 0
	case opacity >= 1:
		return 255
	default:
		return uint8(opacity*255 + 0.5)
	}
}

// scaleBackground returns an RGBA image of w x h with the source fitted
// according to fit and premultiplied by opacity.
func scaleBackground(src image.Image, fit string, w, h int, opacity uint8) *image.RGBA {
	if src == nil || w < 1 || h < 1 {
		return nil
	}
	sb := src.Bounds()
	if sb.Empty() {
		return nil
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	switch fit {
	case "stretch":
		xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, sb, draw.Src, nil)
	case "contain":
		scale := math.Min(float64(w)/float64(sb.Dx()), float64(h)/float64(sb.Dy()))
		dw := max(1, min(w, int(math.Round(float64(sb.Dx())*scale))))
		dh := max(1, min(h, int(math.Round(float64(sb.Dy())*scale))))
		dr := image.Rect((w-dw)/2, (h-dh)/2, (w-dw)/2+dw, (h-dh)/2+dh)
		xdraw.ApproxBiLinear.Scale(dst, dr, src, sb, draw.Src, nil)
	case "tile":
		for y := 0; y < h; y += sb.Dy() {
			for x := 0; x < w; x += sb.Dx() {
				tile := image.Rect(x, y, x+sb.Dx(), y+sb.Dy())
				dr := tile.Intersect(dst.Bounds())
				if dr.Empty() {
					continue
				}
				sp := sb.Min.Add(dr.Min.Sub(tile.Min))
				draw.Draw(dst, dr, src, sp, draw.Src)
			}
		}
	default: // cover
		dstAspect := float64(w) / float64(h)
		srcAspect := float64(sb.Dx()) / float64(sb.Dy())
		var crop image.Rectangle
		if srcAspect > dstAspect {
			cw := min(sb.Dx(), max(1, int(math.Round(float64(sb.Dy())*dstAspect))))
			x := sb.Min.X + (sb.Dx()-cw)/2
			crop = image.Rect(x, sb.Min.Y, x+cw, sb.Max.Y)
		} else {
			ch := min(sb.Dy(), max(1, int(math.Round(float64(sb.Dx())/dstAspect))))
			y := sb.Min.Y + (sb.Dy()-ch)/2
			crop = image.Rect(sb.Min.X, y, sb.Max.X, y+ch)
		}
		xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, crop, draw.Src, nil)
	}
	if opacity < 255 {
		// image.RGBA is premultiplied, so scale every channel, not just alpha.
		for i := 0; i < len(dst.Pix); i++ {
			dst.Pix[i] = uint8(uint32(dst.Pix[i]) * uint32(opacity) / 255)
		}
	}
	return dst
}
