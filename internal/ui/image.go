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
func (p *paneState) handleImageEvent(ev *vt.ImageEvent) {
	switch ev.Action {
	case vt.ImageDeleteAll:
		p.clearImages()
		return
	case vt.ImageMove:
		kept := p.images[:0]
		for _, pl := range p.images {
			if pl.key != ev.Key {
				kept = append(kept, pl)
				continue
			}
			pl.row = ev.DocumentRow
			pl.col = ev.Column
			kept = append(kept, pl)
		}
		p.images = kept
		p.imagePixels = placementPixels(p.images)
		p.viewportDirty = true
		if p.win != nil {
			p.win.Invalidate()
		}
		return
	case vt.ImageDelete:
		before := len(p.images)
		if ev.Key != 0 {
			kept := p.images[:0]
			for _, pl := range p.images {
				if pl.key != ev.Key {
					kept = append(kept, pl)
				}
			}
			p.images = kept
			p.imagePixels = placementPixels(p.images)
			if len(p.images) != before {
				p.viewportDirty = true
				if p.win != nil {
					p.win.Invalidate()
				}
			}
			return
		}
		switch {
		case ev.PlacementID != 0:
			kept := p.images[:0]
			for _, pl := range p.images {
				if pl.imageID == ev.ID && pl.placementID == ev.PlacementID {
					continue
				}
				kept = append(kept, pl)
			}
			p.images = kept
		case ev.ID != 0:
			kept := p.images[:0]
			for _, pl := range p.images {
				if pl.imageID == ev.ID {
					continue
				}
				kept = append(kept, pl)
			}
			p.images = kept
		default:
			p.images = nil
		}
		p.imagePixels = placementPixels(p.images)
		if len(p.images) != before {
			p.viewportDirty = true
			if p.win != nil {
				p.win.Invalidate()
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
		kept := p.images[:0]
		for _, pl := range p.images {
			if pl.imageID == ev.ID && pl.placementID == ev.PlacementID {
				continue
			}
			kept = append(kept, pl)
		}
		p.images = kept
	}
	p.imagePixels = placementPixels(p.images)
	for len(p.images) > 0 && (len(p.images) >= maxImagePlacements || p.imagePixels+declared > maxImagePlacementPixels) {
		// Be a bounded consumer: a client that never deletes images cannot
		// grow the placement list or decoded-pixel budget without limit.
		p.imagePixels -= placementPixelsOf(p.images[0])
		p.images = append(p.images[:0], p.images[1:]...)
	}

	src, ok := decodeInlineImage(ev)
	if !ok {
		slog.Debug("image decode failed", "format", ev.Format, "bytes", len(ev.Data))
		return
	}
	key := ev.Key
	if key == 0 {
		p.nextImageID++
		if p.nextImageID == 0 {
			p.nextImageID = 1
		}
		key = p.nextImageID
	}
	bounds := src.Bounds()
	pixels := bounds.Dx() * bounds.Dy()
	if pixels <= 0 || pixels > maxImagePlacementPixels {
		return
	}
	// The decoded size can be smaller or larger than the header claimed; make
	// room for the real cost too.
	for len(p.images) > 0 && (len(p.images) >= maxImagePlacements || p.imagePixels+pixels > maxImagePlacementPixels) {
		p.imagePixels -= placementPixelsOf(p.images[0])
		p.images = append(p.images[:0], p.images[1:]...)
	}
	p.images = append(p.images, imagePlacement{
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
	p.imagePixels = placementPixels(p.images)
	p.viewportDirty = true
	if p.win != nil {
		p.win.Invalidate()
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
func (p *paneState) renderImages(sc *vt.Screen, scrollback int) []render.Image {
	if len(p.images) == 0 {
		return nil
	}
	// Reflow can grow the retained scrollback beyond the cumulative push
	// count, so evicted may be negative. Keeping the exact value preserves the
	// retained row; clamping it would shift or hide the oldest placements.
	evicted := sc.ScrollbackTotal() - scrollback
	images := make([]render.Image, 0, len(p.images))
	for _, pl := range p.images {
		images = append(images, render.Image{
			ID:     pl.key,
			Row:    pl.row - evicted,
			Col:    pl.col,
			Cols:   pl.cols,
			Rows:   pl.rows,
			Width:  pl.width,
			Height: pl.height,
			X:      pl.xoff,
			Y:      pl.yoff,
			Src:    pl.src,
			Z:      pl.z,
		})
	}
	return images
}

// clearImages drops every placement. It is used by resize, alternate-screen
// switches and terminal reset, where cell geometry or document identity
// changes.
func (p *paneState) clearImages() {
	if len(p.images) == 0 {
		p.imagePixels = 0
		return
	}
	p.images = nil
	p.imagePixels = 0
	p.viewportDirty = true
	if p.win != nil {
		p.win.Invalidate()
	}
}
