package vt

import (
	"bytes"
	"compress/zlib"
	"io"
	"math"
	"strconv"
	"strings"
)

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
		old, existed := s.kittyImages[id]
		oldCost := 0
		if existed {
			oldCost = old.cost()
		}
		newCost := storedImageCost(1, len(data))
		if s.imageStoreBytes-oldCost+newCost > maxStoredImageBytes {
			// The id was allocated above; do not leave a number mapping to an
			// image the application never received.
			s.dropImageNumber(number, id)
			s.kittyReplyID(controls, q, "ENOSPC", id, number)
			return
		}
		if !existed && len(s.kittyImages) >= maxStoredImages {
			s.dropImageNumber(number, id)
			s.kittyReplyID(controls, q, "ENOSPC", id, number)
			return
		}
		if oldCost != 0 {
			s.imageStoreBytes -= oldCost
			s.emitImageDelete(id, 0)
		}
		copied := append([]byte(nil), data...)
		stored := storedImage{
			frames: []kittyFrame{{
				data: copied, format: imageFormat, width: w, height: h,
			}},
			width: w, height: h, current: 0,
		}
		s.kittyImages[id] = stored
		s.imageStoreBytes += stored.cost()
	}
	if display {
		if !s.kittyPlace(controls, data, imageFormat, w, h, id) {
			s.kittyReplyID(controls, q, "ENOSPC", id, number)
			return
		}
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

// storedImageCost is the budget charge for an image with the given frame count
// and payload bytes. It includes the fixed per-image and per-frame bookkeeping
// so a flood of tiny frames cannot hide behind the payload-only byte cap.
func storedImageCost(frames, payload int) int {
	if frames <= 0 {
		return 0
	}
	return storedImageOverhead + frames*storedFrameOverhead + payload
}

// cost returns the accounted size of one stored image, including overhead.
func (im storedImage) cost() int {
	return storedImageCost(len(im.frames), im.bytes())
}

// dropImageNumber removes a number mapping only when it still points at id, so
// a failed transmit cannot clear a mapping another image now owns.
func (s *Screen) dropImageNumber(number, id uint32) {
	if number == 0 || id == 0 {
		return
	}
	if s.kittyImageNumbers[number] == id {
		delete(s.kittyImageNumbers, number)
	}
}

// dropImageNumbersForID removes every client image number mapped to id.
func (s *Screen) dropImageNumbersForID(id uint32) {
	for n, mapped := range s.kittyImageNumbers {
		if mapped == id {
			delete(s.kittyImageNumbers, n)
		}
	}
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
	if !s.kittyPlaceFrame(controls, image, frame, id) {
		s.kittyReplyID(controls, q, "ENOSPC", id, number)
		return
	}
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

func (s *Screen) kittyPlaceFrame(controls map[string]string, image storedImage, frame kittyFrame, id uint32) bool {
	return s.kittyPlaceWithAnimation(controls, id, frame.data, frame.format, image.width, image.height, image.current, image.play, image.loop)
}

func (s *Screen) kittyPlace(controls map[string]string, data []byte, format string, srcW, srcH int, id uint32) bool {
	return s.kittyPlaceWithAnimation(controls, id, data, format, srcW, srcH, 0, 0, 0)
}

func (s *Screen) kittyPlaceWithAnimation(controls map[string]string, id uint32, data []byte, format string, srcW, srcH, current, play, loop int) bool {
	if controls["U"] == "1" {
		return s.kittyVirtualPlace(controls, id, data, format, srcW, srcH)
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
	return s.emitPlacedImageInfo(data, format, srcW, srcH, dispW, dispH, cols, rows, xoff, yoff, z, id, placement, move, &imageAnimInfo{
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
	appending := idx >= len(image.frames)
	if appending && len(image.frames) >= maxStoredFrames {
		s.kittyReplyID(controls, q, "ENOSPC", id, number)
		return
	}
	delta := len(data)
	if !appending {
		delta -= len(image.frames[idx].data)
	} else {
		delta += storedFrameOverhead
	}
	// delta is the change in image.cost() once the frame is written, so
	// imageStoreBytes stays a sum of cost() values.
	if s.imageStoreBytes+delta > maxStoredImageBytes {
		s.kittyReplyID(controls, q, "ENOSPC", id, number)
		return
	}
	gap := 40
	if !appending {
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
	if !appending {
		image.frames[idx] = frame
	} else {
		image.frames = append(image.frames, frame)
	}
	s.kittyImages[id] = image
	s.imageStoreBytes += delta
	queued := s.emit(Event{Kind: EventImage, Image: &ImageEvent{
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
	if !queued {
		// The frame is stored, but the application never saw it. Do not
		// acknowledge success for an event the queue rejected.
		s.kittyReplyID(controls, q, "ENOSPC", id, number)
		return
	}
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
// the id. It reports whether the application received the placement event.
func (s *Screen) kittyVirtualPlace(controls map[string]string, id uint32, data []byte, format string, srcW, srcH int) bool {
	if id == 0 {
		return false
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
	// The UI allocates cols*cellW x rows*cellH pixels for a virtual placement.
	// A client can request 1000x500 cells for a 1x1 source, which would be a
	// multi-hundred-megabyte allocation, so bound the span by the same pixel
	// caps as an inline image.
	cols, rows = clampVirtualCellSpan(cols, rows, cellW, cellH)
	placement := kittyUint32(controls, "p")
	if s.kittyVirtual == nil {
		s.kittyVirtual = make(map[virtualKey]virtualPlacement)
	}
	key := virtualKey{image: id, placement: placement}
	if _, ok := s.kittyVirtual[key]; !ok && len(s.kittyVirtual) >= maxImagePlacements {
		return false
	}
	s.kittyVirtual[key] = virtualPlacement{cols: cols, rows: rows}
	return s.emit(Event{Kind: EventImage, Image: &ImageEvent{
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
				s.imageStoreBytes -= image.cost()
				delete(s.kittyImages, id)
			}
			s.dropImageNumbersForID(id)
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
