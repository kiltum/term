package ui

import (
	"bytes"
	"image"
	_ "image/gif"  // register GIF decoding for image.Decode
	_ "image/jpeg" // register JPEG decoding for image.Decode
	_ "image/png"  // register PNG decoding for image.Decode
	"log/slog"

	"github.com/kiltum/term/internal/render"
	"github.com/kiltum/term/vt"
)

// handleImageEvent decodes an inline-image event and updates the placement
// list. The core has already validated the protocol and computed cursor
// movement; decoding and scaling happen here and in the renderer.
func (a *appState) handleImageEvent(ev *vt.ImageEvent) {
	switch ev.Action {
	case vt.ImageDeleteAll:
		a.clearImages()
		return
	case vt.ImageMove:
		kept := a.images[:0]
		for _, p := range a.images {
			if p.key != ev.Key {
				kept = append(kept, p)
				continue
			}
			p.row = ev.DocumentRow
			p.col = ev.Column
			kept = append(kept, p)
		}
		a.images = kept
		a.imagePixels = placementPixels(a.images)
		a.viewportDirty = true
		if a.win != nil {
			a.win.Invalidate()
		}
		return
	case vt.ImageDelete:
		before := len(a.images)
		if ev.Key != 0 {
			kept := a.images[:0]
			for _, p := range a.images {
				if p.key != ev.Key {
					kept = append(kept, p)
				}
			}
			a.images = kept
			a.imagePixels = placementPixels(a.images)
			if len(a.images) != before {
				a.viewportDirty = true
				if a.win != nil {
					a.win.Invalidate()
				}
			}
			return
		}
		switch {
		case ev.PlacementID != 0:
			kept := a.images[:0]
			for _, p := range a.images {
				if p.imageID == ev.ID && p.placementID == ev.PlacementID {
					continue
				}
				kept = append(kept, p)
			}
			a.images = kept
		case ev.ID != 0:
			kept := a.images[:0]
			for _, p := range a.images {
				if p.imageID == ev.ID {
					continue
				}
				kept = append(kept, p)
			}
			a.images = kept
		default:
			a.images = nil
		}
		a.imagePixels = placementPixels(a.images)
		if len(a.images) != before {
			a.viewportDirty = true
			if a.win != nil {
				a.win.Invalidate()
			}
		}
		return
	case vt.ImagePut:
	default:
		return
	}

	if ev.Cols <= 0 || ev.Rows <= 0 {
		return
	}
	// Reserve the declared pixel budget before decoding. The core reads the
	// image header and caps it at 16 Mi pixels; a rejected image must not be
	// decoded (up to 64 MiB of RGBA) on top of an already full budget.
	declared := ev.Width * ev.Height
	if declared < 0 {
		declared = 0
	}
	if declared > maxImagePlacementPixels {
		slog.Debug("image rejected: pixel cap", "width", ev.Width, "height", ev.Height)
		return
	}
	if ev.ID != 0 && ev.PlacementID != 0 {
		kept := a.images[:0]
		for _, p := range a.images {
			if p.imageID == ev.ID && p.placementID == ev.PlacementID {
				continue
			}
			kept = append(kept, p)
		}
		a.images = kept
	}
	a.imagePixels = placementPixels(a.images)
	for len(a.images) > 0 && (len(a.images) >= maxImagePlacements || a.imagePixels+declared > maxImagePlacementPixels) {
		// Be a bounded consumer: a client that never deletes images cannot
		// grow the placement list or decoded-pixel budget without limit.
		a.imagePixels -= placementPixelsOf(a.images[0])
		a.images = append(a.images[:0], a.images[1:]...)
	}

	src, ok := decodeInlineImage(ev)
	if !ok {
		slog.Debug("image decode failed", "format", ev.Format, "bytes", len(ev.Data))
		return
	}
	key := ev.Key
	if key == 0 {
		a.nextImageID++
		if a.nextImageID == 0 {
			a.nextImageID = 1
		}
		key = a.nextImageID
	}
	bounds := src.Bounds()
	pixels := bounds.Dx() * bounds.Dy()
	if pixels <= 0 || pixels > maxImagePlacementPixels {
		return
	}
	// The decoded size can be smaller or larger than the header claimed; make
	// room for the real cost too.
	for len(a.images) > 0 && (len(a.images) >= maxImagePlacements || a.imagePixels+pixels > maxImagePlacementPixels) {
		a.imagePixels -= placementPixelsOf(a.images[0])
		a.images = append(a.images[:0], a.images[1:]...)
	}
	a.images = append(a.images, imagePlacement{
		key:         key,
		imageID:     ev.ID,
		placementID: ev.PlacementID,
		row:         ev.DocumentRow,
		col:         ev.Column,
		cols:        ev.Cols,
		rows:        ev.Rows,
		width:       ev.DisplayWidth,
		height:      ev.DisplayHeight,
		xoff:        ev.XOffset,
		yoff:        ev.YOffset,
		z:           ev.Z,
		src:         src,
	})
	a.imagePixels = placementPixels(a.images)
	a.viewportDirty = true
	if a.win != nil {
		a.win.Invalidate()
	}
}

const (
	maxImagePlacements      = 32
	maxImagePlacementPixels = 64 << 20
)

func placementPixelsOf(p imagePlacement) int {
	if p.src == nil {
		return 0
	}
	bounds := p.src.Bounds()
	return bounds.Dx() * bounds.Dy()
}

func placementPixels(placements []imagePlacement) int {
	total := 0
	for _, p := range placements {
		total += placementPixelsOf(p)
	}
	return total
}

func decodeInlineImage(ev *vt.ImageEvent) (image.Image, bool) {
	switch ev.Format {
	case "rgba":
		if ev.Width <= 0 || ev.Height <= 0 || len(ev.Data) != ev.Width*ev.Height*4 {
			return nil, false
		}
		return &image.NRGBA{
			Pix:    ev.Data,
			Stride: ev.Width * 4,
			Rect:   image.Rect(0, 0, ev.Width, ev.Height),
		}, true
	case "rgb":
		if ev.Width <= 0 || ev.Height <= 0 || len(ev.Data) != ev.Width*ev.Height*3 {
			return nil, false
		}
		dst := image.NewNRGBA(image.Rect(0, 0, ev.Width, ev.Height))
		for i, j := 0, 0; i+2 < len(ev.Data); i, j = i+3, j+4 {
			dst.Pix[j] = ev.Data[i]
			dst.Pix[j+1] = ev.Data[i+1]
			dst.Pix[j+2] = ev.Data[i+2]
			dst.Pix[j+3] = 255
		}
		return dst, true
	default:
		src, _, err := image.Decode(bytes.NewReader(ev.Data))
		if err != nil {
			return nil, false
		}
		bounds := src.Bounds()
		if bounds.Dx() <= 0 || bounds.Dy() <= 0 {
			return nil, false
		}
		return src, true
	}
}

// renderImages maps monotonic placement rows into the retained document
// coordinates the renderer uses. Row zero is the oldest retained scrollback
// line; the difference between total pushes and retained lines is the number
// of lines evicted.
func (a *appState) renderImages(sc *vt.Screen, scrollback int) []render.Image {
	if len(a.images) == 0 {
		return nil
	}
	// Reflow can grow the retained scrollback beyond the cumulative push
	// count, so evicted may be negative. Keeping the exact value preserves the
	// retained row; clamping it would shift or hide the oldest placements.
	evicted := sc.ScrollbackTotal() - scrollback
	images := make([]render.Image, 0, len(a.images))
	for _, p := range a.images {
		images = append(images, render.Image{
			ID:     p.key,
			Row:    p.row - evicted,
			Col:    p.col,
			Cols:   p.cols,
			Rows:   p.rows,
			Width:  p.width,
			Height: p.height,
			X:      p.xoff,
			Y:      p.yoff,
			Src:    p.src,
			Z:      p.z,
		})
	}
	return images
}

// clearImages drops every placement. It is used by resize, alternate-screen
// switches and terminal reset, where cell geometry or document identity
// changes.
func (a *appState) clearImages() {
	if len(a.images) == 0 {
		a.imagePixels = 0
		return
	}
	a.images = nil
	a.imagePixels = 0
	a.viewportDirty = true
	if a.win != nil {
		a.win.Invalidate()
	}
}
