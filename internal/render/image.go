package render

import (
	"container/list"
	"image"
	"image/draw"
	"sort"

	xdraw "golang.org/x/image/draw"
)

const (
	// maxScaledImages and maxScaledImageBytes bound the scaled-inline-image
	// cache. Entries are evicted least-recently-used first, and an entry that
	// is no longer in the view is dropped immediately.
	maxScaledImages     = 64
	maxScaledImageBytes = 64 << 20
	// maxVirtualImagePixels bounds the full-canvas scaled copy of a kitty
	// Unicode-placeholder source. At four bytes per pixel it is a 16 MiB RGBA
	// allocation. A larger placement is drawn one cell at a time from its source
	// sub-rectangle instead, so a malformed or hostile placement cannot force a
	// giant allocation; the core already clamps placements to 1000x500 cells,
	// but the renderer does not rely on that.
	maxVirtualImagePixels = 4 << 20
)

type scaledImageKey struct {
	id          uint32
	generation  uint32
	placementID uint32
	virtual     bool
	width       int
	height      int
}

// scaledImageEntry is one LRU cache node. img is the scaled RGBA copy and size
// is its byte cost (len(Pix)).
type scaledImageEntry struct {
	key  scaledImageKey
	img  *image.RGBA
	size int
}

// drawImages composites inline images over the cells. The caller marks a full
// frame when placements change; damaged-row frames redraw the visible image
// pixels so a partially repainted row cannot punch a hole through an image.
// Only the horizontal bands of a placement that intersect rows repainted this
// frame are composited: an already-final row must not have a translucent image
// blended into it again.
func (r *Renderer) drawImages(images []Image, first int, bounds image.Rectangle, painted []bool) {
	if len(images) == 0 {
		return
	}
	r.imageOrder = append(r.imageOrder[:0], images...)
	sort.SliceStable(r.imageOrder, func(i, j int) bool {
		if r.imageOrder[i].Z != r.imageOrder[j].Z {
			return r.imageOrder[i].Z < r.imageOrder[j].Z
		}
		return r.imageOrder[i].ID < r.imageOrder[j].ID
	})
	for _, im := range r.imageOrder {
		if im.Src == nil {
			continue
		}
		width, height := im.Width, im.Height
		if width <= 0 {
			width = im.Cols * r.cellW
		}
		if height <= 0 {
			height = im.Rows * r.cellH
		}
		if width <= 0 || height <= 0 {
			continue
		}
		y := (im.Row-first)*r.cellH + im.Y
		if y >= bounds.Max.Y || y+height <= bounds.Min.Y {
			continue
		}
		dst := image.Rect(
			im.Col*r.cellW+im.X,
			y,
			im.Col*r.cellW+im.X+width,
			y+height,
		)
		// Clip the placement vertically to the frame, then draw one band per
		// repainted viewport row it covers. The scaled copy maps one pixel to one
		// destination pixel, so a band's source offset is its distance from the
		// placement's top edge (plus the scaled copy's own origin).
		top := max(dst.Min.Y, bounds.Min.Y)
		bottom := min(dst.Max.Y, bounds.Max.Y)
		if top >= bottom {
			continue
		}
		scaled := r.scaledImage(im, width, height)
		if scaled == nil {
			continue
		}
		sb := scaled.Bounds()
		firstRow := top / r.cellH
		lastRow := (bottom - 1) / r.cellH
		for vy := firstRow; vy <= lastRow; vy++ {
			if vy < 0 || vy >= len(painted) || !painted[vy] {
				continue
			}
			bandTop := max(top, vy*r.cellH)
			bandBottom := min(bottom, (vy+1)*r.cellH)
			if bandTop >= bandBottom {
				continue
			}
			src := image.Pt(sb.Min.X, sb.Min.Y+(bandTop-dst.Min.Y))
			draw.Draw(r.img, image.Rect(dst.Min.X, bandTop, dst.Max.X, bandBottom), scaled, src, draw.Over)
		}
	}
}

// VirtualKey identifies one virtual placement source.
type VirtualKey struct {
	ID, PlacementID uint32
}

// drawVirtualCell draws the cell-sized slice of a virtual image. The full image
// is scaled once through the normal image cache, then the (row,column) slice is
// blitted into the cell so overlapping cell changes and scrollback clipping work.
// A placement whose full canvas would exceed maxVirtualImagePixels is drawn
// from its source sub-rectangle instead, so the renderer never allocates an
// unbounded canvas even if the core fails to clamp a placement.
func (r *Renderer) drawVirtualCell(v VirtualImage, row, col uint16, dst image.Rectangle) {
	if int(row) >= v.Rows || int(col) >= v.Cols {
		return
	}
	width := v.Cols * r.cellW
	height := v.Rows * r.cellH
	if width <= 0 || height <= 0 {
		return
	}
	if int64(width)*int64(height) > maxVirtualImagePixels {
		r.drawVirtualCellRegion(v, row, col, dst)
		return
	}
	scaled := r.scaledImage(Image{
		ID: v.ID, PlacementID: v.PlacementID, Virtual: true, Src: v.Src, Width: width, Height: height,
	}, width, height)
	if scaled == nil {
		return
	}
	sx := int(col) * r.cellW
	sy := int(row) * r.cellH
	b := scaled.Bounds()
	src := image.Rect(sx+b.Min.X, sy+b.Min.Y, sx+b.Min.X+r.cellW, sy+b.Min.Y+r.cellH)
	if src.Min.X >= b.Max.X || src.Min.Y >= b.Max.Y {
		return
	}
	src = src.Intersect(b)
	if src.Empty() {
		return
	}
	draw.Draw(r.img, dst, scaled, src.Min, draw.Over)
}

// drawVirtualCellRegion draws one cell of an oversized virtual placement
// without materialising the scaled full canvas. It maps the cell's pixel span
// back to a source sub-rectangle, scales that rectangle into a reusable
// cell-sized buffer and blits it into dst.
func (r *Renderer) drawVirtualCellRegion(v VirtualImage, row, col uint16, dst image.Rectangle) {
	if v.Src == nil || r.cellW <= 0 || r.cellH <= 0 {
		return
	}
	srcBounds := v.Src.Bounds()
	sw, sh := int64(srcBounds.Dx()), int64(srcBounds.Dy())
	if sw <= 0 || sh <= 0 {
		return
	}
	width := int64(v.Cols) * int64(r.cellW)
	height := int64(v.Rows) * int64(r.cellH)
	if width <= 0 || height <= 0 {
		return
	}

	// The cell's pixel span in the scaled canvas.
	x0 := int64(col) * int64(r.cellW)
	x1 := x0 + int64(r.cellW)
	y0 := int64(row) * int64(r.cellH)
	y1 := y0 + int64(r.cellH)

	// Map the span to source pixels. Round the start down and the end up so the
	// sub-rectangle is never empty, and clamp to the source bounds.
	sx0 := int64(srcBounds.Min.X) + sw*x0/width
	sx1 := int64(srcBounds.Min.X) + (sw*x1+width-1)/width
	sy0 := int64(srcBounds.Min.Y) + sh*y0/height
	sy1 := int64(srcBounds.Min.Y) + (sh*y1+height-1)/height
	if sx0 < int64(srcBounds.Min.X) {
		sx0 = int64(srcBounds.Min.X)
	}
	if sy0 < int64(srcBounds.Min.Y) {
		sy0 = int64(srcBounds.Min.Y)
	}
	if sx1 > int64(srcBounds.Max.X) {
		sx1 = int64(srcBounds.Max.X)
	}
	if sy1 > int64(srcBounds.Max.Y) {
		sy1 = int64(srcBounds.Max.Y)
	}
	if sx1 <= sx0 || sy1 <= sy0 {
		return
	}
	src := image.Rect(int(sx0), int(sy0), int(sx1), int(sy1))

	scratch := r.virtualScratch
	if scratch == nil || scratch.Bounds().Dx() != r.cellW || scratch.Bounds().Dy() != r.cellH {
		scratch = image.NewRGBA(image.Rect(0, 0, r.cellW, r.cellH))
		r.virtualScratch = scratch
	}
	xdraw.ApproxBiLinear.Scale(scratch, scratch.Bounds(), v.Src, src, draw.Src, nil)
	draw.Draw(r.img, dst, scratch, scratch.Bounds().Min, draw.Over)
}

// scaledImage returns the placement at its display size, caching the result
// across frames and damage repaints. The cache is bounded by bytes and entry
// count and evicts least-recently-used entries first.
func (r *Renderer) scaledImage(im Image, width, height int) image.Image {
	srcBounds := im.Src.Bounds()
	if srcBounds.Dx() == width && srcBounds.Dy() == height {
		// Already at display size: draw the source directly. Copying a native
		// NRGBA/YCbCr source into the cache would retain a full-size duplicate
		// for no gain.
		return im.Src
	}
	if im.ID != 0 {
		key := scaledImageKey{id: im.ID, generation: im.Generation, placementID: im.PlacementID, virtual: im.Virtual, width: width, height: height}
		if elem, ok := r.imageCache[key]; ok {
			r.imageLRU.MoveToFront(elem)
			return elem.Value.(*scaledImageEntry).img
		}
		dst := image.NewRGBA(image.Rect(0, 0, width, height))
		xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), im.Src, srcBounds, draw.Src, nil)
		r.putScaledImage(key, dst)
		return dst
	}
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), im.Src, srcBounds, draw.Src, nil)
	return dst
}

// putScaledImage inserts a scaled placement and evicts LRU entries until both
// the byte budget and the entry cap hold. A single image larger than the budget
// evicts itself, which is intentional: it is still returned to the caller.
func (r *Renderer) putScaledImage(key scaledImageKey, img *image.RGBA) {
	if r.imageLRU == nil {
		r.imageLRU = list.New()
	}
	if r.imageLimit <= 0 {
		r.imageLimit = maxScaledImageBytes
	}
	size := len(img.Pix)
	if size > r.imageLimit {
		// Callers still draw the returned copy, but retaining an entry bigger
		// than the whole budget would just evict everything else.
		return
	}
	elem := r.imageLRU.PushFront(&scaledImageEntry{key: key, img: img, size: size})
	r.imageCache[key] = elem
	r.imageBytes += size
	for r.imageLRU.Len() > 0 && (r.imageBytes > r.imageLimit || r.imageLRU.Len() > maxScaledImages) {
		r.evictScaledImage(r.imageLRU.Back())
	}
}

// evictScaledImage removes one cache element from both the list and the map.
func (r *Renderer) evictScaledImage(elem *list.Element) {
	if elem == nil {
		return
	}
	entry := elem.Value.(*scaledImageEntry)
	r.imageLRU.Remove(elem)
	delete(r.imageCache, entry.key)
	r.imageBytes -= entry.size
}

// pruneScaledImages drops cached placements that are no longer in the view, so
// deleting or scrolling an image away releases its scaled copy instead of
// waiting for the LRU to turn it over. Normal placements are matched by image
// id; virtual placeholder sources are matched by (image id, placement id),
// because one image can back several Unicode placements.
func (r *Renderer) pruneScaledImages(images []Image, virtual []VirtualImage) {
	if len(r.imageCache) == 0 {
		return
	}
	if r.imagePresent == nil {
		r.imagePresent = make(map[uint32]struct{}, len(images))
	} else {
		clear(r.imagePresent)
	}
	for _, im := range images {
		if im.ID != 0 {
			r.imagePresent[im.ID] = struct{}{}
		}
	}
	if r.virtualPresent == nil {
		r.virtualPresent = make(map[VirtualKey]struct{}, len(virtual))
	} else {
		clear(r.virtualPresent)
	}
	for i := range virtual {
		v := &virtual[i]
		if v.Src == nil || v.Cols < 1 || v.Rows < 1 {
			continue
		}
		r.virtualPresent[VirtualKey{ID: v.ID, PlacementID: v.PlacementID}] = struct{}{}
	}
	for elem := r.imageLRU.Back(); elem != nil; {
		prev := elem.Prev()
		entry := elem.Value.(*scaledImageEntry)
		if entry.key.id != 0 {
			if entry.key.virtual {
				if _, ok := r.virtualPresent[VirtualKey{ID: entry.key.id, PlacementID: entry.key.placementID}]; !ok {
					r.evictScaledImage(elem)
				}
			} else if _, ok := r.imagePresent[entry.key.id]; !ok {
				r.evictScaledImage(elem)
			}
		}
		elem = prev
	}
}
