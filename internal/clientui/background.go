package clientui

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

type bgCacheKey struct {
	id      uint64
	w, h    int
	fit     string
	opacity uint8
}

// paintBackground paints the configured presentation background image behind
// all panes, including the padding inset. It is client-local: the core never
// sees the image.
func (st *clientState) paintBackground(gtx layout.Context, content image.Rectangle) {
	bg := st.opts.Background
	if bg == nil || bg.Src == nil || content.Empty() {
		return
	}
	w, h := content.Dx(), content.Dy()
	key := bgCacheKey{id: bg.ID, w: w, h: h, fit: normalizeBgFit(bg.Fit), opacity: bgOpacityByte(bg.Opacity)}
	if st.bgCache == nil || st.bgKey != key {
		st.bgCache = scaleBg(bg.Src, key.fit, w, h, key.opacity)
		st.bgKey = key
	}
	if st.bgCache == nil {
		return
	}
	stack := op.Offset(content.Min).Push(gtx.Ops)
	paint.NewImageOp(st.bgCache).Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	stack.Pop()
}

func normalizeBgFit(fit string) string {
	switch strings.ToLower(strings.TrimSpace(fit)) {
	case "contain", "stretch", "tile":
		return strings.ToLower(strings.TrimSpace(fit))
	default:
		return "cover"
	}
}

func bgOpacityByte(opacity float32) uint8 {
	switch {
	case opacity <= 0:
		return 0
	case opacity >= 1:
		return 255
	default:
		return uint8(opacity*255 + 0.5)
	}
}

func scaleBg(src image.Image, fit string, w, h int, opacity uint8) *image.RGBA {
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
	default:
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
		for i := 0; i < len(dst.Pix); i++ {
			dst.Pix[i] = uint8(uint32(dst.Pix[i]) * uint32(opacity) / 255)
		}
	}
	return dst
}
