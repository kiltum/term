package vt

import (
	"bytes"
	"encoding/base64"
	"image"
	_ "image/gif"  // register GIF decoding for image.DecodeConfig
	_ "image/jpeg" // register JPEG decoding for image.DecodeConfig
	_ "image/png"  // register PNG decoding for image.DecodeConfig
	"math"
)

// Inline images are attacker-controlled. These caps are enforced before any
// pixel buffer is created or any image is handed to the application.
const (
	maxImageBytes       = 32 << 20 // encoded or decoded file data
	maxStoredImageBytes = 64 << 20 // all kitty transmitted images together
	maxImagePixels      = 16 << 20 // source image area
	maxImageDimension   = 16384
	maxImageCols        = 1000
	maxImageRows        = 500
	// maxImagePlacements mirrors the UI's placement budget. The core keeps the
	// same number so it can tell the application which anchor it dropped.
	maxImagePlacements = 32
	// maxStoredImages and maxStoredFrames bound the number of entries the
	// kitty store keeps, not just their payload bytes: millions of tiny frames
	// would otherwise turn the byte cap into gigabytes of bookkeeping.
	maxStoredImages = 64
	maxStoredFrames = 1024
	// storedImageOverhead and storedFrameOverhead approximate the map entry,
	// storedImage struct, kittyFrame struct and slice slot each stored item
	// costs in addition to its payload, so imageStoreBytes accounts for them.
	storedImageOverhead = 64
	storedFrameOverhead = 64
	// fallbackImageCellW/H keep image sizing useful before the UI has reported
	// real cell metrics (for example in headless tests).
	fallbackImageCellW = 8
	fallbackImageCellH = 16
)

// screenImagePlacement is the anchor the core keeps so reflow can move an
// image with its line. row is monotonic (scrollback pushes plus cursor row).
// alt marks a placement made on the alternate screen, which is never reflowed.
type screenImagePlacement struct {
	key         uint32
	imageID     uint32
	placementID uint32
	row, col    int
	alt         bool
}

// clearImages drops every transmitted image and any partial transfer.
func (s *Screen) clearImages() {
	s.kittyImages = nil
	s.kittyImageNumbers = nil
	s.nextKittyImageID = 0
	s.kittyVirtual = nil
	s.imageStoreBytes = 0
	s.kittyChunk = kittyTransfer{}
	s.itermChunk = itermTransfer{}
	s.imagePlaced = false
	s.imagePlacements = nil
	s.nextImageKey = 0
}

func (s *Screen) imageCellSize() (int, int) {
	w, h := s.cellW, s.cellH
	if w <= 0 {
		w = fallbackImageCellW
	}
	if h <= 0 {
		h = fallbackImageCellH
	}
	return w, h
}

func ceilDiv(a, b int) int {
	if a <= 0 || b <= 0 {
		return 0
	}
	return (a + b - 1) / b
}

func clampImagePixels(w, h int) (int, int) {
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	scale := 1.0
	if w > maxImageDimension {
		scale = math.Min(scale, float64(maxImageDimension)/float64(w))
	}
	if h > maxImageDimension {
		scale = math.Min(scale, float64(maxImageDimension)/float64(h))
	}
	// Division instead of multiplication: w*h can overflow int64 for
	// attacker-controlled dimensions, silently disabling the cap.
	if int64(h) > int64(maxImagePixels)/int64(w) {
		scale = math.Min(scale, math.Sqrt(float64(maxImagePixels)/(float64(w)*float64(h))))
	}
	if scale >= 1 {
		return w, h
	}
	outW := int(math.Round(float64(w) * scale))
	outH := int(math.Round(float64(h) * scale))
	if outW < 1 {
		outW = 1
	}
	if outH < 1 {
		outH = 1
	}
	return outW, outH
}

// imageDimensions returns the source dimensions for an embedded image. Raw
// formats carry their dimensions in the control data; encoded formats are read
// from the header without decoding the pixels.
func imageDimensions(data []byte, format string, width, height int) (int, int, bool) {
	if format == "rgb" || format == "rgba" {
		bpp := 3
		if format == "rgba" {
			bpp = 4
		}
		if width <= 0 || height <= 0 || width > maxImageDimension || height > maxImageDimension ||
			int64(width)*int64(height) > maxImagePixels {
			return 0, 0, false
		}
		if len(data) != width*height*bpp {
			return 0, 0, false
		}
		return width, height, true
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return 0, 0, false
	}
	if cfg.Width > maxImageDimension || cfg.Height > maxImageDimension ||
		int64(cfg.Width)*int64(cfg.Height) > maxImagePixels {
		return 0, 0, false
	}
	return cfg.Width, cfg.Height, true
}

// emitPlacedImage sends a placement to the application and advances the cursor
// when the protocol asks for it. DocumentRow is monotonic across scrollback
// growth and eviction; the UI subtracts the current evicted count.
//
// Data is not copied: the event references the caller's slice, which must not
// be mutated after this call. Every producer here passes a freshly decoded or
// stored buffer that the core itself never rewrites.
func (s *Screen) emitPlacedImage(data []byte, format string, srcW, srcH, dispW, dispH, cols, rows int, moveCursor bool) {
	s.emitPlacedImageInfo(data, format, srcW, srcH, dispW, dispH, cols, rows, 0, 0, 0, 0, 0, moveCursor, nil)
}

// imageAnimInfo carries playback metadata attached to an animation image's
// placement event.
type imageAnimInfo struct {
	current, play, loop int
}

// emitPlacedImageInfo queues a placement event and advances the cursor when the
// protocol asks for it. It reports whether the application will see the
// placement; callers that acknowledge the sequence must not reply OK when it is
// false, because the event queue (or its image byte budget) rejected it.
func (s *Screen) emitPlacedImageInfo(data []byte, format string, srcW, srcH, dispW, dispH, cols, rows, xoff, yoff, z int, id, placement uint32, moveCursor bool, anim *imageAnimInfo) bool {
	if cols < 1 || rows < 1 || srcW < 1 || srcH < 1 || dispW < 1 || dispH < 1 {
		return false
	}
	cols = min(cols, maxImageCols)
	rows = min(rows, maxImageRows)
	row := s.scrollback.total + s.cursor.y
	key := s.nextImageKey + 1
	if key == 0 {
		key = 1
	}
	// Make room first so the drop events precede the new placement. An anchor
	// dropped here is still remembered by the UI; the keyed delete removes it.
	for len(s.imagePlacements) >= maxImagePlacements {
		old := s.imagePlacements[0]
		s.imagePlacements = append(s.imagePlacements[:0], s.imagePlacements[1:]...)
		s.emit(Event{Kind: EventImage, Image: &ImageEvent{Action: ImageDelete, Key: old.key}})
	}
	event := &ImageEvent{
		Action:        ImagePut,
		Key:           key,
		ID:            id,
		PlacementID:   placement,
		Data:          data,
		Format:        format,
		Width:         srcW,
		Height:        srcH,
		DisplayWidth:  dispW,
		DisplayHeight: dispH,
		Cols:          cols,
		Rows:          rows,
		Column:        s.cursor.x,
		DocumentRow:   row,
		XOffset:       xoff,
		YOffset:       yoff,
		Z:             z,
	}
	if anim != nil {
		event.CurrentFrame = anim.current + 1
		event.Play = anim.play
		event.Loop = anim.loop
	}
	queued := s.emit(Event{Kind: EventImage, Image: event})
	if !queued {
		// The application never saw this placement, so do not record an anchor
		// it cannot match and do not move the cursor past an image that was not
		// displayed.
		return false
	}
	s.imagePlaced = true
	s.nextImageKey = key
	s.imagePlacements = append(s.imagePlacements, screenImagePlacement{
		key: key, imageID: id, placementID: placement, row: row, col: s.cursor.x,
		alt: s.usingAlt,
	})
	if moveCursor {
		s.advanceImageCursor(rows)
	}
	return true
}

// advanceImageCursor moves to the start of the line after an inline image.
// Kitty and iTerm2 both advance past the placement by default.
func (s *Screen) advanceImageCursor(rows int) {
	if rows <= 0 {
		return
	}
	s.cursor.x = s.left
	s.cursor.pendingWrap = false
	s.pending.valid = false
	for i := 0; i < rows; i++ {
		s.lineFeed()
	}
	s.markRow(s.cursor.y)
}

// emitImageDelete asks the application to drop one image or every image.
func (s *Screen) emitImageDelete(id, placement uint32) {
	s.removeImagePlacements(id, placement)
	s.emit(Event{Kind: EventImage, Image: &ImageEvent{
		Action: ImageDelete, ID: id, PlacementID: placement,
	}})
}

func (s *Screen) emitImageDeleteAll() {
	s.imagePlacements = nil
	s.imagePlaced = false
	s.emit(Event{Kind: EventImage, Image: &ImageEvent{Action: ImageDeleteAll}})
}

func (s *Screen) removeImagePlacements(id, placement uint32) {
	if id == 0 && placement == 0 {
		s.imagePlacements = nil
		return
	}
	kept := s.imagePlacements[:0]
	for _, p := range s.imagePlacements {
		if id != 0 && p.imageID != id {
			kept = append(kept, p)
			continue
		}
		if placement != 0 && p.placementID != placement {
			kept = append(kept, p)
			continue
		}
	}
	s.imagePlacements = kept
}

// imageAnchors converts core placements to absolute rows in the pre-reflow
// primary+scrollback document. Placements that have already fallen out of the
// retained document report a negative row and are dropped by the reflow.
func (s *Screen) imageAnchors() []reflowCursor {
	evicted := s.scrollback.total - s.scrollback.len()
	anchors := make([]reflowCursor, len(s.imagePlacements))
	for i, p := range s.imagePlacements {
		if p.alt {
			// Alternate-screen placements are anchored to the fixed-size alt
			// buffer, not the primary document. The reflow must leave them
			// alone; applyMovedImages keeps them.
			anchors[i] = reflowCursor{y: -1, x: p.col}
			continue
		}
		anchors[i] = reflowCursor{y: p.row - evicted, x: p.col}
	}
	return anchors
}

// applyMovedImages updates core anchors from a reflow result and emits the
// matching moves/deletes. moved rows are retained document rows.
func (s *Screen) applyMovedImages(moved []reflowCursor) {
	if len(s.imagePlacements) == 0 {
		return
	}
	evicted := s.scrollback.total - s.scrollback.len()
	kept := s.imagePlacements[:0]
	for i, p := range s.imagePlacements {
		if p.alt {
			// Not part of the primary reflow; keep it untouched.
			kept = append(kept, p)
			continue
		}
		if i >= len(moved) || moved[i].y < 0 {
			s.emit(Event{Kind: EventImage, Image: &ImageEvent{Action: ImageDelete, Key: p.key}})
			continue
		}
		p.row = moved[i].y + evicted
		p.col = moved[i].x
		kept = append(kept, p)
		s.emit(Event{Kind: EventImage, Image: &ImageEvent{
			Action: ImageMove, Key: p.key, DocumentRow: p.row, Column: p.col,
		}})
	}
	s.imagePlacements = kept
}

func decodeImageBase64(text string) ([]byte, bool) {
	if len(text) > maxImageBytes*4/3+8 {
		return nil, false
	}
	decoded, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		// Some clients omit the final base64 padding on the last chunk.
		decoded, err = base64.RawStdEncoding.DecodeString(text)
	}
	if err != nil || len(decoded) == 0 || len(decoded) > maxImageBytes {
		return nil, false
	}
	return decoded, true
}

// clampVirtualCellSpan uniformly shrinks a virtual placement's cell span so the
// pixels the UI will allocate stay within the inline-image caps: each pixel
// dimension no larger than maxImageDimension and the total area no larger than
// maxImagePixels. The requested cols:rows aspect is preserved up to integer
// rounding and the span never drops below 1x1.
func clampVirtualCellSpan(cols, rows, cellW, cellH int) (int, int) {
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	if cellW < 1 {
		cellW = 1
	}
	if cellH < 1 {
		cellH = 1
	}
	// A cell larger than the dimension cap can never satisfy the limit; clamp
	// the modelled size so the products below cannot overflow int64.
	if cellW > maxImageDimension {
		cellW = maxImageDimension
	}
	if cellH > maxImageDimension {
		cellH = maxImageDimension
	}
	pw := int64(cols) * int64(cellW)
	ph := int64(rows) * int64(cellH)
	scale := 1.0
	if pw > maxImageDimension {
		scale = math.Min(scale, float64(maxImageDimension)/float64(pw))
	}
	if ph > maxImageDimension {
		scale = math.Min(scale, float64(maxImageDimension)/float64(ph))
	}
	if area := pw * ph; area > maxImagePixels {
		scale = math.Min(scale, math.Sqrt(float64(maxImagePixels)/float64(area)))
	}
	if scale >= 1 {
		return cols, rows
	}
	// Flooring both extents keeps every product at or below the scaled value,
	// so the caps still hold after the integer conversion.
	return max(int(math.Floor(float64(cols)*scale)), 1),
		max(int(math.Floor(float64(rows)*scale)), 1)
}
