package vt

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"image"
	_ "image/gif"  // register GIF decoding for image.DecodeConfig
	_ "image/jpeg" // register JPEG decoding for image.DecodeConfig
	_ "image/png"  // register PNG decoding for image.DecodeConfig
	"io"
	"math"
	"strconv"
	"strings"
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

type kittyFrame struct {
	data   []byte
	format string
	width  int
	height int
	// gap is milliseconds before the next frame; -1 means gapless.
	gap int
}

type storedImage struct {
	// frames[0] is the root image; frame numbers in the protocol are 1-based.
	frames  []kittyFrame
	width   int
	height  int
	current int // 0-based frame index
	play    int // 0 stopped, 2 loading, 3 running
	loop    int // 0 unspecified (infinite), 1 infinite, n = n-1 loops
}

type virtualKey struct {
	image, placement uint32
}

type virtualPlacement struct {
	cols, rows int
}

type kittyTransfer struct {
	active   bool
	controls map[string]string
	data     []byte
}

type itermTransfer struct {
	active bool
	params map[string]string
	// data holds the raw base64 text accumulated across FilePart chunks. It is
	// decoded once at FileEnd so chunk boundaries need not align to 4 bytes.
	data []byte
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
	if area := int64(w) * int64(h); area > maxImagePixels {
		scale = math.Min(scale, math.Sqrt(float64(maxImagePixels)/float64(area)))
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

func (s *Screen) emitPlacedImageInfo(data []byte, format string, srcW, srcH, dispW, dispH, cols, rows, xoff, yoff, z int, id, placement uint32, moveCursor bool, anim *imageAnimInfo) {
	if cols < 1 || rows < 1 || srcW < 1 || srcH < 1 || dispW < 1 || dispH < 1 {
		return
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
		return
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

// --- iTerm2 OSC 1337 ------------------------------------------------------

func (s *Screen) oscITerm(parts []string) {
	body := oscJoin(parts, 1)
	if body == "" {
		return
	}
	switch {
	case strings.HasPrefix(body, "FilePart="):
		s.appendITermPart(body[len("FilePart="):])
		return
	case body == "FileEnd" || strings.HasPrefix(body, "FileEnd;"):
		s.finishITerm()
		return
	}

	paramsText, dataText := body, ""
	if i := strings.IndexByte(body, ':'); i >= 0 {
		paramsText, dataText = body[:i], body[i+1:]
	}
	tokens := strings.Split(paramsText, ";")
	if len(tokens) == 0 {
		return
	}
	switch {
	case strings.HasPrefix(tokens[0], "File="):
		params := parseITermParams(tokens, "File=")
		if params["inline"] != "1" {
			return
		}
		data, ok := decodeImageBase64(dataText)
		if !ok {
			return
		}
		s.placeITerm(params, data)
	case strings.HasPrefix(tokens[0], "MultipartFile="):
		params := parseITermParams(tokens, "MultipartFile=")
		s.itermChunk = itermTransfer{active: params["inline"] == "1", params: params}
	}
}

func parseITermParams(tokens []string, prefix string) map[string]string {
	params := map[string]string{}
	if len(tokens) == 0 {
		return params
	}
	add := func(token string) {
		if key, value, ok := strings.Cut(token, "="); ok {
			params[strings.ToLower(strings.TrimSpace(key))] = strings.TrimSpace(value)
		}
	}
	add(strings.TrimPrefix(tokens[0], prefix))
	for _, token := range tokens[1:] {
		add(token)
	}
	return params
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

// appendITermPart accumulates raw base64 text. Chunks need not end on a
// 4-byte boundary, so decoding happens once in finishITerm rather than per
// part; the encoded-size cap still bounds the buffer.
func (s *Screen) appendITermPart(text string) {
	if !s.itermChunk.active {
		return
	}
	if len(s.itermChunk.data)+len(text) > maxImageBytes*4/3+8 {
		s.itermChunk = itermTransfer{}
		return
	}
	s.itermChunk.data = append(s.itermChunk.data, text...)
}

func (s *Screen) finishITerm() {
	if !s.itermChunk.active {
		s.itermChunk = itermTransfer{}
		return
	}
	params := s.itermChunk.params
	text := s.itermChunk.data
	s.itermChunk = itermTransfer{}
	if len(text) == 0 {
		return
	}
	data, ok := decodeImageBase64(string(text))
	if !ok {
		return
	}
	s.placeITerm(params, data)
}

func (s *Screen) placeITerm(params map[string]string, data []byte) {
	srcW, srcH, ok := imageDimensions(data, "auto", 0, 0)
	if !ok {
		return
	}
	cellW, cellH := s.imageCellSize()
	dispW, dispH := s.itermDisplaySize(srcW, srcH, params, cellW, cellH)
	dispW, dispH = clampImagePixels(dispW, dispH)
	cols := min(max(ceilDiv(dispW, cellW), 1), maxImageCols)
	rows := min(max(ceilDiv(dispH, cellH), 1), maxImageRows)
	s.emitPlacedImage(data, "auto", srcW, srcH, dispW, dispH, cols, rows, true)
}

func (s *Screen) itermDisplaySize(srcW, srcH int, params map[string]string, cellW, cellH int) (int, int) {
	preserve := params["preserveaspectratio"] != "0"
	screenW := s.cols * cellW
	screenH := s.rows * cellH
	width, hasW := itermDimension(params["width"], cellW, screenW)
	height, hasH := itermDimension(params["height"], cellH, screenH)
	switch {
	case hasW && hasH:
		if preserve {
			scale := math.Min(float64(width)/float64(srcW), float64(height)/float64(srcH))
			return max(int(float64(srcW)*scale), 1), max(int(float64(srcH)*scale), 1)
		}
		return width, height
	case hasW:
		return max(width, 1), max(width*srcH/srcW, 1)
	case hasH:
		return max(height*srcW/srcH, 1), max(height, 1)
	default:
		return srcW, srcH
	}
}

// itermDimension resolves N (cells), Npx, N% or auto. auto and malformed
// values report "not specified".
func itermDimension(spec string, cellPx, screenPx int) (int, bool) {
	spec = strings.ToLower(strings.TrimSpace(spec))
	if spec == "" || spec == "auto" {
		return 0, false
	}
	multiplier := cellPx
	value := spec
	switch {
	case strings.HasSuffix(value, "px"):
		multiplier = 1
		value = strings.TrimSuffix(value, "px")
	case strings.HasSuffix(value, "%"):
		multiplier = screenPx / 100
		value = strings.TrimSuffix(value, "%")
	}
	n, err := strconv.Atoi(value)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n * multiplier, true
}

// --- kitty graphics protocol ----------------------------------------------

func (s *Screen) apcDispatch(payload []byte) {
	s.finalizePlaceholder()
	if len(payload) < 1 || payload[0] != 'G' {
		return
	}
	body := string(payload[1:])
	controlsText, dataText, _ := strings.Cut(body, ";")
	controls := parseKittyControls(controlsText)

	if s.kittyChunk.active {
		if !s.appendKittyChunk(controls, dataText) {
			s.kittyChunk = kittyTransfer{}
			return
		}
		if controls["m"] == "1" {
			return
		}
		stored := s.kittyChunk
		s.kittyChunk = kittyTransfer{}
		s.processKitty(stored.controls, stored.data)
		return
	}
	if controls["m"] == "1" {
		chunk := kittyTransfer{active: true, controls: controls}
		if !s.appendKittyChunkTo(&chunk, dataText) {
			return
		}
		s.kittyChunk = chunk
		return
	}
	data, ok := decodeImageBase64(dataText)
	if !ok && dataText != "" {
		s.kittyReply(controls, kittyInt(controls, "q", 0), "EBADF", nil)
		return
	}
	s.processKitty(controls, data)
}

func parseKittyControls(text string) map[string]string {
	controls := map[string]string{}
	// A graphics command has a handful of controls; bound the split so a
	// comma flood cannot allocate an unbounded map.
	const maxControlFields = 64
	for _, field := range strings.SplitN(text, ",", maxControlFields+1) {
		if field == "" {
			continue
		}
		if key, value, ok := strings.Cut(field, "="); ok {
			controls[key] = value
		}
	}
	return controls
}

func (s *Screen) appendKittyChunk(controls map[string]string, dataText string) bool {
	if controls["m"] != "1" && controls["m"] != "0" && controls["m"] != "" {
		return false
	}
	return s.appendKittyChunkTo(&s.kittyChunk, dataText)
}

func (s *Screen) appendKittyChunkTo(chunk *kittyTransfer, dataText string) bool {
	data, ok := decodeImageBase64(dataText)
	if !ok && dataText != "" {
		return false
	}
	if len(chunk.data)+len(data) > maxImageBytes {
		return false
	}
	chunk.data = append(chunk.data, data...)
	return true
}

func (s *Screen) processKitty(controls map[string]string, data []byte) {
	action := controls["a"]
	if action == "" {
		action = "t"
	}
	q := kittyInt(controls, "q", 0)
	if controls["i"] != "" && controls["I"] != "" {
		// i and I name the same image in two different ways; the protocol
		// rejects commands that specify both.
		s.kittyReply(controls, q, "EINVAL", nil)
		return
	}
	if action == "q" {
		s.kittyQuery(controls, q)
		return
	}
	if medium := controls["t"]; medium != "" && medium != "d" {
		// File, shared-memory and temporary-file transfers would read local
		// files on behalf of terminal output. Only inline streams are allowed.
		s.kittyReply(controls, q, "EBADF", nil)
		return
	}
	if controls["o"] != "" && controls["o"] != "z" {
		s.kittyReply(controls, q, "EINVAL", nil)
		return
	}
	if controls["o"] == "z" {
		decompressed, ok := inflateImage(data)
		if !ok {
			s.kittyReply(controls, q, "EINVAL", nil)
			return
		}
		data = decompressed
	}

	switch action {
	case "d":
		s.kittyDelete(controls, q)
	case "p":
		s.kittyPlaceStored(controls, q)
	case "t", "T":
		s.kittyTransmit(controls, data, action == "T", q)
	case "f":
		s.kittyFrame(controls, data, q)
	case "a":
		s.kittyAnimate(controls, q)
	case "c":
		// Frame composition is a bandwidth optimisation; clients that query
		// e=c can fall back to full animation frames, which are supported.
		s.kittyReply(controls, q, "EINVAL", nil)
	default:
		s.kittyReply(controls, q, "EINVAL", nil)
	}
}

func inflateImage(data []byte) ([]byte, bool) {
	zr, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, false
	}
	defer func() { _ = zr.Close() }()
	out, err := io.ReadAll(io.LimitReader(zr, maxImageBytes+1))
	if err != nil || len(out) == 0 || len(out) > maxImageBytes {
		return nil, false
	}
	return out, true
}

func (s *Screen) kittyTransmit(controls map[string]string, data []byte, display bool, q int) {
	format := kittyInt(controls, "f", 32)
	var imageFormat string
	switch format {
	case 24:
		imageFormat = "rgb"
	case 32:
		imageFormat = "rgba"
	case 100:
		imageFormat = "png"
	default:
		s.kittyReply(controls, q, "EINVAL", nil)
		return
	}
	srcW := kittyInt(controls, "s", 0)
	srcH := kittyInt(controls, "v", 0)
	w, h, ok := imageDimensions(data, imageFormat, srcW, srcH)
	if !ok {
		s.kittyReply(controls, q, "EINVAL", nil)
		return
	}
	id, number, ok := s.kittyImageRef(controls)
	if !ok {
		s.kittyReply(controls, q, "EINVAL", nil)
		return
	}
	if number != 0 {
		id = s.kittyNewImageID(number)
	}
	if id != 0 {
		if s.kittyImages == nil {
			s.kittyImages = map[uint32]storedImage{}
		}
		old := s.kittyImages[id]
		if s.imageStoreBytes-old.bytes()+len(data) > maxStoredImageBytes {
			s.kittyReplyID(controls, q, "EINVAL", id, number)
			return
		}
		if old.bytes() != 0 {
			s.imageStoreBytes -= old.bytes()
			s.emitImageDelete(id, 0)
		}
		copied := append([]byte(nil), data...)
		s.kittyImages[id] = storedImage{
			frames: []kittyFrame{{
				data: copied, format: imageFormat, width: w, height: h,
			}},
			width: w, height: h, current: 0,
		}
		s.imageStoreBytes += len(copied)
	}
	if display {
		s.kittyPlace(controls, data, imageFormat, w, h, id)
	}
	s.kittyReplyID(controls, q, "OK", id, number)
}

// bytes returns the stored payload bytes for one image, including frames.
func (im storedImage) bytes() int {
	n := 0
	for _, f := range im.frames {
		n += len(f.data)
	}
	return n
}

func (s *Screen) kittyPlaceStored(controls map[string]string, q int) {
	id, number, ok := s.kittyImageRef(controls)
	if !ok {
		s.kittyReply(controls, q, "EINVAL", nil)
		return
	}
	image, found := s.kittyImages[id]
	if !found {
		s.kittyReplyID(controls, q, "ENOENT", id, number)
		return
	}
	// Always send the root frame as the placement data so the UI can seed its
	// frame table; CurrentFrame tells it which decoded frame to show.
	frame := image.frame(0)
	s.kittyPlaceFrame(controls, image, frame, id)
	s.kittyReplyID(controls, q, "OK", id, number)
}

// frame returns one frame, clamping to the root frame if the index is stale.
func (im storedImage) frame(i int) kittyFrame {
	if len(im.frames) == 0 {
		return kittyFrame{}
	}
	if i < 0 || i >= len(im.frames) {
		i = 0
	}
	return im.frames[i]
}

func (s *Screen) kittyPlaceFrame(controls map[string]string, image storedImage, frame kittyFrame, id uint32) {
	s.kittyPlaceWithAnimation(controls, id, frame.data, frame.format, image.width, image.height, image.current, image.play, image.loop)
}

func (s *Screen) kittyPlace(controls map[string]string, data []byte, format string, srcW, srcH int, id uint32) {
	s.kittyPlaceWithAnimation(controls, id, data, format, srcW, srcH, 0, 0, 0)
}

func (s *Screen) kittyPlaceWithAnimation(controls map[string]string, id uint32, data []byte, format string, srcW, srcH, current, play, loop int) {
	if controls["U"] == "1" {
		s.kittyVirtualPlace(controls, id, data, format, srcW, srcH)
		return
	}
	cellW, cellH := s.imageCellSize()
	cols := kittyInt(controls, "c", 0)
	rows := kittyInt(controls, "r", 0)
	dispW, dispH, cols, rows := s.kittyDisplaySize(srcW, srcH, cols, rows, cellW, cellH)
	dispW, dispH = clampImagePixels(dispW, dispH)
	xoff := kittyInt(controls, "X", 0)
	yoff := kittyInt(controls, "Y", 0)
	z := kittyInt(controls, "z", 0)
	placement := kittyUint32(controls, "p")
	move := controls["C"] != "1"
	s.emitPlacedImageInfo(data, format, srcW, srcH, dispW, dispH, cols, rows, xoff, yoff, z, id, placement, move, &imageAnimInfo{
		current: current, play: play, loop: loop,
	})
}

// kittyFrame handles animation frame transmission. Only full-canvas frames are
// accepted; partial-frame composition is rejected with EINVAL, which clients
// discover through the e=f/e=c feature queries.
func (s *Screen) kittyFrame(controls map[string]string, data []byte, q int) {
	id, number, ok := s.kittyImageRef(controls)
	if !ok {
		s.kittyReply(controls, q, "EINVAL", nil)
		return
	}
	if id == 0 {
		s.kittyReplyID(controls, q, "ENOENT", id, number)
		return
	}
	image, found := s.kittyImages[id]
	if !found {
		s.kittyReplyID(controls, q, "ENOENT", id, number)
		return
	}
	_, imageFormat, ok := kittyImageFormat(controls)
	if !ok {
		s.kittyReplyID(controls, q, "EINVAL", id, number)
		return
	}
	srcW := kittyInt(controls, "s", 0)
	srcH := kittyInt(controls, "v", 0)
	w, h, ok := imageDimensions(data, imageFormat, srcW, srcH)
	if !ok || w != image.width || h != image.height {
		// Partial frames need pixel composition, which is not implemented.
		s.kittyReplyID(controls, q, "EINVAL", id, number)
		return
	}
	if kittyInt(controls, "x", 0) != 0 || kittyInt(controls, "y", 0) != 0 {
		s.kittyReplyID(controls, q, "EINVAL", id, number)
		return
	}
	frameNo := kittyInt(controls, "r", 0)
	if frameNo < 0 || frameNo > len(image.frames)+1 {
		s.kittyReplyID(controls, q, "EINVAL", id, number)
		return
	}
	if frameNo == 0 {
		frameNo = len(image.frames) + 1
	}
	idx := frameNo - 1
	oldBytes := 0
	if idx < len(image.frames) {
		oldBytes = len(image.frames[idx].data)
	}
	if s.imageStoreBytes-oldBytes+len(data) > maxStoredImageBytes {
		s.kittyReplyID(controls, q, "ENOSPC", id, number)
		return
	}
	gap := 40
	if idx < len(image.frames) {
		gap = image.frames[idx].gap
	}
	if _, present := controls["z"]; present {
		gap = kittyInt(controls, "z", 0)
		if gap == 0 {
			gap = 40
		}
	}
	if frameNo == 1 && controls["z"] == "" {
		gap = 0
	}
	copied := append([]byte(nil), data...)
	frame := kittyFrame{
		data: copied, format: imageFormat, width: w, height: h,
		gap: gap,
	}
	if idx < len(image.frames) {
		image.frames[idx] = frame
	} else {
		image.frames = append(image.frames, frame)
	}
	s.kittyImages[id] = image
	s.imageStoreBytes += len(copied) - oldBytes
	s.emit(Event{Kind: EventImage, Image: &ImageEvent{
		Action:      ImageFrame,
		ID:          id,
		PlacementID: kittyUint32(controls, "p"),
		Data:        data,
		Format:      imageFormat,
		Width:       w,
		Height:      h,
		ImageWidth:  image.width,
		ImageHeight: image.height,
		Frame:       frameNo,
		FrameGap:    gap,
		FrameW:      w,
		FrameH:      h,
	}})
	s.kittyReplyID(controls, q, "OK", id, number)
}

// kittyAnimate handles animation control: playback state, current frame,
// loop count and frame gaps.
func (s *Screen) kittyAnimate(controls map[string]string, q int) {
	id, number, ok := s.kittyImageRef(controls)
	if !ok {
		s.kittyReply(controls, q, "EINVAL", nil)
		return
	}
	image, found := s.kittyImages[id]
	if !found {
		s.kittyReplyID(controls, q, "ENOENT", id, number)
		return
	}
	play := -1
	loop := -1
	frameGap := -2
	frameNo := 0
	if _, present := controls["s"]; present {
		play = kittyInt(controls, "s", 0)
		if play != 1 && play != 2 && play != 3 {
			s.kittyReplyID(controls, q, "EINVAL", id, number)
			return
		}
		image.play = play
	}
	if _, present := controls["v"]; present {
		loop = kittyInt(controls, "v", 0)
		if loop < 0 {
			loop = 0
		}
		image.loop = loop
	}
	if _, present := controls["r"]; present {
		frameNo = kittyInt(controls, "r", 0)
		if frameNo < 1 || frameNo > len(image.frames) {
			s.kittyReplyID(controls, q, "EINVAL", id, number)
			return
		}
		if _, presentGap := controls["z"]; presentGap {
			gap := kittyInt(controls, "z", 0)
			if gap == 0 {
				gap = 40
			}
			image.frames[frameNo-1].gap = gap
			frameGap = gap
		}
	}
	if _, present := controls["c"]; present {
		current := kittyInt(controls, "c", 0)
		if current < 1 || current > len(image.frames) {
			s.kittyReplyID(controls, q, "EINVAL", id, number)
			return
		}
		image.current = current - 1
	}
	s.kittyImages[id] = image
	current := image.current + 1
	if len(image.frames) == 0 {
		current = 0
	}
	s.emit(Event{Kind: EventImage, Image: &ImageEvent{
		Action:       ImageAnimate,
		ID:           id,
		Play:         play,
		Loop:         loop,
		CurrentFrame: current,
		Frame:        frameNo,
		FrameGap:     frameGap,
	}})
	// Kitty sends no acknowledgement for a successful animation-control
	// command, and clients such as kitten icat do not read one. Replying OK
	// would leave the bytes echoing in the shell after the client exits.
}

func kittyImageFormat(controls map[string]string) (format int, imageFormat string, ok bool) {
	switch kittyInt(controls, "f", 32) {
	case 24:
		return 24, "rgb", true
	case 32:
		return 32, "rgba", true
	case 100:
		return 100, "png", true
	default:
		return 0, "", false
	}
}

// kittyVirtualPlace records a U=1 placement and sends its source to the
// application. Nothing is painted until a U+10EEEE placeholder cell references
// the id.
func (s *Screen) kittyVirtualPlace(controls map[string]string, id uint32, data []byte, format string, srcW, srcH int) {
	if id == 0 {
		return
	}
	cellW, cellH := s.imageCellSize()
	cols := kittyInt(controls, "c", 0)
	rows := kittyInt(controls, "r", 0)
	if cols <= 0 {
		cols = max(ceilDiv(srcW, cellW), 1)
	}
	if rows <= 0 {
		rows = max(ceilDiv(srcH, cellH), 1)
	}
	cols = min(cols, maxImageCols)
	rows = min(rows, maxImageRows)
	placement := kittyUint32(controls, "p")
	if s.kittyVirtual == nil {
		s.kittyVirtual = make(map[virtualKey]virtualPlacement)
	}
	key := virtualKey{image: id, placement: placement}
	if _, ok := s.kittyVirtual[key]; !ok && len(s.kittyVirtual) >= maxImagePlacements {
		return
	}
	s.kittyVirtual[key] = virtualPlacement{cols: cols, rows: rows}
	s.emit(Event{Kind: EventImage, Image: &ImageEvent{
		Action:      ImageVirtual,
		ID:          id,
		PlacementID: placement,
		Data:        data,
		Format:      format,
		Width:       srcW,
		Height:      srcH,
		Cols:        cols,
		Rows:        rows,
	}})
}

func (s *Screen) kittyDisplaySize(srcW, srcH, c, r, cellW, cellH int) (dispW, dispH, cols, rows int) {
	if c > 0 && r > 0 {
		cols, rows = min(c, maxImageCols), min(r, maxImageRows)
		scale := math.Min(float64(cols*cellW)/float64(srcW), float64(rows*cellH)/float64(srcH))
		return max(int(float64(srcW)*scale), 1), max(int(float64(srcH)*scale), 1), cols, rows
	}
	if c > 0 {
		cols = min(c, maxImageCols)
		dispW = cols * cellW
		dispH = dispW * srcH / srcW
		rows = min(max(ceilDiv(dispH, cellH), 1), maxImageRows)
		return dispW, dispH, cols, rows
	}
	if r > 0 {
		rows = min(r, maxImageRows)
		dispH = rows * cellH
		dispW = dispH * srcW / srcH
		cols = min(max(ceilDiv(dispW, cellW), 1), maxImageCols)
		return dispW, dispH, cols, rows
	}
	cols = min(max(ceilDiv(srcW, cellW), 1), maxImageCols)
	rows = min(max(ceilDiv(srcH, cellH), 1), maxImageRows)
	return srcW, srcH, cols, rows
}

func (s *Screen) kittyDelete(controls map[string]string, q int) {
	switch controls["d"] {
	case "", "a", "A":
		s.clearImages()
		s.emitImageDeleteAll()
	case "i", "I":
		id, _, ok := s.kittyImageRef(controls)
		if !ok {
			s.kittyReply(controls, q, "EINVAL", nil)
			return
		}
		placement := kittyUint32(controls, "p")
		if id != 0 {
			if image, found := s.kittyImages[id]; found {
				s.imageStoreBytes -= image.bytes()
				delete(s.kittyImages, id)
			}
			for n, mapped := range s.kittyImageNumbers {
				if mapped == id {
					delete(s.kittyImageNumbers, n)
				}
			}
			for key := range s.kittyVirtual {
				if key.image == id && (placement == 0 || key.placement == placement) {
					delete(s.kittyVirtual, key)
				}
			}
			s.emitImageDelete(id, placement)
		}
		// Deletion, like animation control, is acknowledged only on failure.
		return
	case "p", "P":
		id, _, ok := s.kittyImageRef(controls)
		if !ok {
			s.kittyReply(controls, q, "EINVAL", nil)
			return
		}
		if id != 0 {
			s.emitImageDelete(id, kittyUint32(controls, "p"))
		}
		return
	default:
		s.kittyReply(controls, q, "EINVAL", nil)
		return
	}
}

func (s *Screen) kittyQuery(controls map[string]string, q int) {
	if e := controls["e"]; e != "" {
		var extra []string
		if kittySupportsAction(e) {
			extra = append(extra, "e="+e)
			if controls["C"] == "1" {
				extra = append(extra, "C=1")
			}
			if controls["U"] == "1" {
				extra = append(extra, "U=1")
			}
		}
		s.kittyReply(controls, q, "OK", extra)
		return
	}
	if medium := controls["t"]; medium != "" && medium != "d" {
		s.kittyReply(controls, q, "EBADF", nil)
		return
	}
	s.kittyReply(controls, q, "OK", nil)
}

func kittySupportsAction(action string) bool {
	switch action {
	case "t", "T", "p", "d", "f", "a":
		return true
	default:
		return false
	}
}

func (s *Screen) kittyReply(controls map[string]string, q int, message string, extra []string) {
	if q == 2 || (q == 1 && message == "OK") {
		return
	}
	fields := make([]string, 0, 3+len(extra))
	if id := kittyInt(controls, "i", 0); id != 0 {
		fields = append(fields, "i="+strconv.Itoa(id))
	}
	if placement := kittyInt(controls, "p", 0); placement != 0 {
		fields = append(fields, "p="+strconv.Itoa(placement))
	}
	fields = append(fields, extra...)
	s.replyf("\x1b_G%s;%s\x1b\\", strings.Join(fields, ","), message)
}

// kittyReplyID echoes the effective image id and, when the request used an
// image number, that number. A number creation reply therefore carries both the
// assigned id and the client's number, as the protocol requires.
func (s *Screen) kittyReplyID(controls map[string]string, q int, message string, id, number uint32) {
	if q == 2 || (q == 1 && message == "OK") {
		return
	}
	fields := make([]string, 0, 4)
	if id != 0 {
		fields = append(fields, "i="+strconv.FormatUint(uint64(id), 10))
	}
	if number != 0 {
		fields = append(fields, "I="+strconv.FormatUint(uint64(number), 10))
	}
	if placement := kittyInt(controls, "p", 0); placement != 0 {
		fields = append(fields, "p="+strconv.Itoa(placement))
	}
	s.replyf("\x1b_G%s;%s\x1b\\", strings.Join(fields, ","), message)
}

// kittyImageRef resolves the kitty image reference. A command normally uses
// either the image id key i or the image number key I; both at once is invalid.
// For a number the newest image created with it is returned, or 0 if none.
func (s *Screen) kittyImageRef(controls map[string]string) (id, number uint32, ok bool) {
	id = kittyUint32(controls, "i")
	number = kittyUint32(controls, "I")
	if id != 0 && number != 0 {
		return 0, 0, false
	}
	if number != 0 {
		id = s.kittyImageNumbers[number]
	}
	return id, number, true
}

// kittyNewImageID allocates an image id for a client-supplied image number and
// records it as the newest image for that number.
func (s *Screen) kittyNewImageID(number uint32) uint32 {
	if s.kittyImageNumbers == nil {
		s.kittyImageNumbers = make(map[uint32]uint32)
	}
	for {
		s.nextKittyImageID++
		if s.nextKittyImageID == 0 {
			s.nextKittyImageID = 1
		}
		if _, used := s.kittyImages[s.nextKittyImageID]; !used {
			s.kittyImageNumbers[number] = s.nextKittyImageID
			return s.nextKittyImageID
		}
	}
}

func kittyUint32(controls map[string]string, key string) uint32 {
	value, ok := controls[key]
	if !ok || value == "" {
		return 0
	}
	n, err := strconv.ParseUint(value, 10, 32)
	if err != nil {
		return 0
	}
	return uint32(n)
}

func kittyInt(controls map[string]string, key string, def int) int {
	value, ok := controls[key]
	if !ok || value == "" {
		return def
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return def
	}
	return n
}
