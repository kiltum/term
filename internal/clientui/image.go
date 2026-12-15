package clientui

import (
	"bytes"
	"image"
	_ "image/gif"  // register GIF decoding for image.Decode
	_ "image/jpeg" // register JPEG decoding for image.Decode
	_ "image/png"  // register PNG decoding for image.Decode
	"log/slog"
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/render"
	"github.com/kiltum/term/vt"
)

// protocolImage converts a wire image payload to the vt event the image
// manager consumes.
func protocolImage(in *protocol.ImagePayload) *vt.ImageEvent {
	return &vt.ImageEvent{
		Action: in.Action, Key: in.Key, ID: in.ID, PlacementID: in.PlacementID,
		Data: in.Data, Format: in.Format,
		Width: in.Width, Height: in.Height,
		DisplayWidth: in.DisplayWidth, DisplayHeight: in.DisplayHeight,
		Cols: in.Cols, Rows: in.Rows, Column: in.Column, DocumentRow: in.DocumentRow,
		XOffset: in.XOffset, YOffset: in.YOffset, Z: in.Z,
		Frame: in.Frame, CurrentFrame: in.CurrentFrame, FrameGap: in.FrameGap,
		ImageWidth: in.ImageWidth, ImageHeight: in.ImageHeight,
		FrameX: in.FrameX, FrameY: in.FrameY, FrameW: in.FrameW, FrameH: in.FrameH,
		Play: in.Play, Loop: in.Loop,
	}
}

// handleImageEvent decodes an inline-image event and updates the placement
// list. The core has already validated the protocol and computed cursor
// movement; decoding and scaling happen here and in the renderer.
func (p *paneState) handleImageEvent(ev *vt.ImageEvent) {
	switch ev.Action {
	case vt.ImageDeleteAll:
		p.clearImages()
		return
	case vt.ImageFrame:
		p.handleAnimationFrame(ev)
		return
	case vt.ImageAnimate:
		p.handleAnimationEvent(ev)
		return
	case vt.ImageVirtual:
		p.handleVirtualImage(ev)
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
		p.invalidateMedia()
		return
	case vt.ImageDelete:
		if ev.ID != 0 && ev.PlacementID == 0 {
			delete(p.animations, ev.ID)
		}
		p.deleteVirtual(ev.ID, ev.PlacementID)
		before := len(p.images)
		if ev.Key != 0 {
			kept := p.images[:0]
			for _, pl := range p.images {
				if pl.key != ev.Key {
					kept = append(kept, pl)
				}
			}
			p.images = kept
			p.pruneAnimations()
			p.imagePixels = placementPixels(p.images)
			if len(p.images) != before {
				p.invalidateMedia()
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
		p.pruneAnimations()
		p.imagePixels = placementPixels(p.images)
		if len(p.images) != before {
			p.invalidateMedia()
		}
		return
	case vt.ImagePut:
	default:
		return
	}

	if ev.Cols <= 0 || ev.Rows <= 0 {
		return
	}
	// Reserve the decoded pixel budget from the real header before decoding.
	// A rejected image must not be decoded (up to 64 MiB of RGBA) on top of an
	// already full budget.
	claim, ok := imagePixelClaim(ev)
	if !ok {
		slog.Debug("image rejected: pixel cap", "width", ev.Width, "height", ev.Height)
		return
	}
	declared := int(claim)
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
	for len(p.images) > 0 && (len(p.images)+len(p.virtual) >= maxImagePlacements || p.imageBudgetPixels()+declared > maxImagePlacementPixels) {
		// Be a bounded consumer: a client that never deletes images cannot
		// grow the placement list or decoded-pixel budget without limit.
		p.imagePixels -= placementPixelsOf(p.images[0])
		p.images = append(p.images[:0], p.images[1:]...)
		p.pruneAnimations()
	}
	if len(p.images)+len(p.virtual) >= maxImagePlacements || p.imageBudgetPixels()+declared > maxImagePlacementPixels {
		return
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
	// The decoded size can be larger than the reserve claim; make room for the
	// real cost too.
	for len(p.images) > 0 && (len(p.images)+len(p.virtual) >= maxImagePlacements || p.imageBudgetPixels()+pixels > maxImagePlacementPixels) {
		p.imagePixels -= placementPixelsOf(p.images[0])
		p.images = append(p.images[:0], p.images[1:]...)
		p.pruneAnimations()
	}
	if len(p.images)+len(p.virtual) >= maxImagePlacements || p.imageBudgetPixels()+pixels > maxImagePlacementPixels {
		return
	}
	// Only retain the decoded root once the placement is actually accepted;
	// noteAnimationRoot also makes it the animation source for this id.
	if ev.ID != 0 {
		p.noteAnimationRoot(ev, src)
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
		generation:  p.animationGeneration(ev.ID),
		src:         p.animationSource(ev.ID, src),
	})
	p.imagePixels = placementPixels(p.images)
	slog.Debug("clientui: image placed", "key", key, "id", ev.ID, "cols", ev.Cols, "rows", ev.Rows, "px", pixels)
	p.invalidateMedia()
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

// hasPlacementFor reports whether at least one current placement uses the kitty
// image id. Animation frames for an unplaced image are only remote data; the
// UI must not decode or tick them until something displays the image.
func (p *paneState) hasPlacementFor(id uint32) bool {
	if id == 0 {
		return false
	}
	for i := range p.images {
		if p.images[i].imageID == id {
			return true
		}
	}
	return false
}

// pruneAnimations drops decoded animation roots that no remaining placement
// references. noteAnimationRoot keeps the root for every ImagePut with an id,
// so without this an image evicted by the placement or pixel budget would keep
// its decoded pixels alive in p.animations and bypass the budget. The core
// re-sends the root when the image is placed again, so dropping it is safe.
func (p *paneState) pruneAnimations() {
	for id := range p.animations {
		if !p.hasPlacementFor(id) {
			delete(p.animations, id)
		}
	}
}

// maxDecodedImagePixels matches vt's source-image area cap (16 Mi px). The
// check runs on the header before decode so a tiny compressed payload cannot
// make the UI allocate a much larger RGBA image.
const maxDecodedImagePixels = 16 << 20

// imagePixelClaim returns the decoded pixel area to reserve before decoding.
// Compressed formats are measured from their own header instead of trusting
// dimensions carried in the event, which may be malformed or lie about a
// highly compressed payload.
func imagePixelClaim(ev *vt.ImageEvent) (int64, bool) {
	switch ev.Format {
	case "rgba", "rgb":
		px := int64(ev.Width) * int64(ev.Height)
		if px <= 0 || px > maxDecodedImagePixels {
			return 0, false
		}
		return px, true
	default:
		cfg, _, err := image.DecodeConfig(bytes.NewReader(ev.Data))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
			return 0, false
		}
		px := int64(cfg.Width) * int64(cfg.Height)
		if px <= 0 || px > maxDecodedImagePixels {
			return 0, false
		}
		if declared := int64(ev.Width) * int64(ev.Height); declared > px {
			if declared > maxDecodedImagePixels {
				return 0, false
			}
			px = declared
		}
		return px, true
	}
}

// imageBudgetPixels is the combined decoded-pixel budget across regular
// placements, virtual placements and retained animation roots. Animation
// frames that are currently displayed are already counted by placements; an
// extra retained frame-0 root is charged once per running animation.
func (p *paneState) imageBudgetPixels() int {
	total := p.imagePixels + p.virtualPixels
	for _, a := range p.animations {
		if a.current != 0 && len(a.frames) > 0 && a.frames[0].src != nil {
			total += animationPixels(a.frames[0].src)
		}
	}
	return total
}

// prospectiveImageBudget returns the decoded-pixel total if every placement of
// image id used a source of framePixels pixels, including other placements,
// virtual images and retained animation roots. It lets refreshAnimation refuse
// a frame switch that would push the pane over its shared budget.
func (p *paneState) prospectiveImageBudget(id uint32, framePixels int) int {
	total := p.virtualPixels
	for _, pl := range p.images {
		if pl.imageID == id {
			total += framePixels
		} else {
			total += placementPixelsOf(pl)
		}
	}
	for _, a := range p.animations {
		if a.current != 0 && len(a.frames) > 0 && a.frames[0].src != nil {
			total += animationPixels(a.frames[0].src)
		}
	}
	return total
}

func decodeInlineImage(ev *vt.ImageEvent) (image.Image, bool) {
	switch ev.Format {
	case "rgba":
		if ev.Width <= 0 || ev.Height <= 0 || int64(ev.Width)*int64(ev.Height) > maxDecodedImagePixels ||
			len(ev.Data) != ev.Width*ev.Height*4 {
			return nil, false
		}
		return &image.NRGBA{
			Pix:    ev.Data,
			Stride: ev.Width * 4,
			Rect:   image.Rect(0, 0, ev.Width, ev.Height),
		}, true
	case "rgb":
		if ev.Width <= 0 || ev.Height <= 0 || int64(ev.Width)*int64(ev.Height) > maxDecodedImagePixels ||
			len(ev.Data) != ev.Width*ev.Height*3 {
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
		cfg, _, err := image.DecodeConfig(bytes.NewReader(ev.Data))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 ||
			int64(cfg.Width)*int64(cfg.Height) > maxDecodedImagePixels {
			return nil, false
		}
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
func (p *paneState) renderImages(m *client.Mirror) []render.Image {
	if len(p.images) == 0 {
		return nil
	}
	// Reflow can grow the retained scrollback beyond the cumulative push
	// count, so evicted may be negative. Keeping the exact value preserves the
	// retained row; clamping it would shift or hide the oldest placements.
	evicted := int(m.ScrollbackTotal()) - m.ScrollbackLen()
	images := make([]render.Image, 0, len(p.images))
	for _, pl := range p.images {
		images = append(images, render.Image{
			ID:         pl.key,
			Generation: pl.generation,
			Row:        pl.row - evicted,
			Col:        pl.col,
			Cols:       pl.cols,
			Rows:       pl.rows,
			Width:      pl.width,
			Height:     pl.height,
			X:          pl.xoff,
			Y:          pl.yoff,
			Src:        pl.src,
			Z:          pl.z,
		})
	}
	return images
}

// clearImages drops every placement. It is used by resize, alternate-screen
// switches and terminal reset, where cell geometry or document identity
// changes.
func (p *paneState) clearImages() {
	// Virtual-only or animation-only state (no regular placement) still draws
	// pixels, so it must invalidate the viewport too.
	hadImages := len(p.images) > 0 || len(p.animations) > 0 || len(p.virtual) > 0
	clear(p.animations)
	clear(p.virtual)
	p.virtualPixels = 0
	p.images = nil
	p.imagePixels = 0
	if !hadImages {
		return
	}
	p.invalidateMedia()
}

const (
	// maxAnimationFrames bounds the frame table for one image.
	maxAnimationFrames = 512
	// maxAnimationBytes bounds compressed frame data retained by the UI.
	maxAnimationBytes = 64 << 20
)

// imageAnimation is the frame table and playback state for one kitty image.
// frames[0].src is the decoded root image; other frames keep their compressed
// data and are decoded only while current, so a long GIF does not hold every
// decoded frame in memory.
type imageAnimation struct {
	frames     []animationFrame
	width      int
	height     int
	current    int
	play       int
	loop       int
	loopsDone  int
	next       time.Time
	generation uint32
	bytes      int
}

type animationFrame struct {
	src    image.Image
	data   []byte
	format string
	width  int
	height int
	gap    int
}

// frame returns a frame image, decoding compressed frame data on demand.
func (a *imageAnimation) frame(i int) image.Image {
	if a == nil || i < 0 || i >= len(a.frames) {
		return nil
	}
	f := &a.frames[i]
	if f.src == nil && len(f.data) > 0 {
		src, ok := decodeInlineImage(&vt.ImageEvent{
			Format: f.format, Data: f.data,
			Width: f.width, Height: f.height,
		})
		if !ok {
			return nil
		}
		f.src = src
	}
	return f.src
}

func animationPixels(img image.Image) int {
	if img == nil {
		return 0
	}
	b := img.Bounds()
	return b.Dx() * b.Dy()
}

// ensureAnimationFrame grows the frame table so index idx exists.
func (a *imageAnimation) ensureFrame(idx int) bool {
	if idx < 0 || idx >= maxAnimationFrames {
		return false
	}
	if idx < len(a.frames) {
		return true
	}
	grow := idx + 1
	a.frames = append(a.frames, make([]animationFrame, grow-len(a.frames))...)
	return true
}

// noteAnimationRoot records the root frame from an ImagePut event and applies
// any animation metadata the placement carried.
func (p *paneState) noteAnimationRoot(ev *vt.ImageEvent, src image.Image) {
	width, height := ev.Width, ev.Height
	if width <= 0 || height <= 0 {
		b := src.Bounds()
		width, height = b.Dx(), b.Dy()
	}
	if p.animations == nil {
		p.animations = make(map[uint32]*imageAnimation)
	}
	a := p.animations[ev.ID]
	if a == nil {
		a = &imageAnimation{width: width, height: height}
		p.animations[ev.ID] = a
	}
	if a.width <= 0 || a.height <= 0 {
		a.width, a.height = width, height
	}
	if !a.ensureFrame(0) {
		return
	}
	a.bytes -= len(a.frames[0].data)
	a.frames[0] = animationFrame{src: src, width: width, height: height, gap: 0}
	if ev.CurrentFrame > 0 {
		a.setCurrent(ev.CurrentFrame - 1)
	}
	if ev.Play > 0 {
		a.setPlayback(ev.Play, time.Now())
	}
	p.refreshAnimation(ev.ID)
}

// handleAnimationFrame decodes one full animation frame and stores it in the
// image's table. Partial frames are rejected by the core, so no composition is
// needed here.
func (p *paneState) handleAnimationFrame(ev *vt.ImageEvent) {
	if ev.ID == 0 || ev.Frame < 1 {
		return
	}
	if p.animations == nil {
		p.animations = make(map[uint32]*imageAnimation)
	}
	a := p.animations[ev.ID]
	if a == nil {
		a = &imageAnimation{width: ev.ImageWidth, height: ev.ImageHeight}
		p.animations[ev.ID] = a
	}
	idx := ev.Frame - 1
	if !a.ensureFrame(idx) {
		return
	}
	oldBytes := len(a.frames[idx].data)
	if a.bytes-oldBytes+len(ev.Data) > maxAnimationBytes {
		slog.Debug("animation frame data budget exceeded", "id", ev.ID)
		return
	}
	data := append([]byte(nil), ev.Data...)
	a.frames[idx] = animationFrame{
		data: data, format: ev.Format,
		width: ev.Width, height: ev.Height,
		gap: ev.FrameGap,
	}
	a.bytes += len(data) - oldBytes
	if ev.ImageWidth > 0 && ev.ImageHeight > 0 {
		a.width, a.height = ev.ImageWidth, ev.ImageHeight
	}
	if idx == 0 && (a.width == 0 || a.height == 0) {
		a.width, a.height = ev.Width, ev.Height
	}
	if a.current >= len(a.frames) {
		a.current = 0
	}
	// A loading animation parked on its last frame resumes when a new frame
	// arrives.
	if a.play == 2 && a.next.IsZero() && a.current < len(a.frames)-1 {
		a.next = time.Now().Add(a.delay())
	}
	if idx == a.current {
		p.refreshAnimation(ev.ID)
	} else {
		p.invalidateMedia()
	}
}

// handleAnimationEvent applies a kitty animation-control event.
func (p *paneState) handleAnimationEvent(ev *vt.ImageEvent) {
	if ev.ID == 0 {
		return
	}
	a := p.animations[ev.ID]
	if a == nil {
		return
	}
	if ev.Frame > 0 && ev.Frame <= len(a.frames) && ev.FrameGap != -2 {
		a.frames[ev.Frame-1].gap = ev.FrameGap
	}
	if ev.Loop >= 0 {
		a.loop = ev.Loop
	}
	if ev.CurrentFrame > 0 {
		a.setCurrent(ev.CurrentFrame - 1)
	}
	if ev.Play > 0 {
		a.setPlayback(ev.Play, time.Now())
	}
	p.refreshAnimation(ev.ID)
}

func (a *imageAnimation) setCurrent(i int) {
	if i < 0 {
		i = 0
	}
	if len(a.frames) > 0 && i >= len(a.frames) {
		i = len(a.frames) - 1
	}
	a.current = i
	a.generation++
}

func (a *imageAnimation) setPlayback(play int, now time.Time) {
	if play == 2 || play == 3 {
		if a.play != 2 && a.play != 3 {
			a.loopsDone = 0
		}
		a.play = play
		if a.next.IsZero() {
			a.next = now.Add(a.delay())
		}
		return
	}
	a.play = 1
	a.next = time.Time{}
}

// minAnimationInterval is the floor for a frame delay. Kitty allows gapless
// animations, but scheduling a repaint for "now" every frame would let an
// application drive the client at an unbounded rate.
const minAnimationInterval = 16 * time.Millisecond

func (a *imageAnimation) delay() time.Duration {
	if a.current < 0 || a.current >= len(a.frames) {
		return 40 * time.Millisecond
	}
	gap := a.frames[a.current].gap
	if gap < 0 {
		return minAnimationInterval
	}
	if gap == 0 {
		return 40 * time.Millisecond
	}
	d := time.Duration(gap) * time.Millisecond
	if d < minAnimationInterval {
		d = minAnimationInterval
	}
	return d
}

// refreshAnimation updates every placement that uses the image and marks the
// pane for a repaint.
func (p *paneState) refreshAnimation(id uint32) {
	a := p.animations[id]
	if a == nil {
		return
	}
	// Frames for an image that is not on screen are kept compressed; decoding
	// them here would let a client allocate large sources that are never drawn.
	if !p.hasPlacementFor(id) {
		return
	}
	if a.current < 0 || a.current >= len(a.frames) {
		return
	}
	f := &a.frames[a.current]
	if f.src == nil && f.width > 0 && f.height > 0 &&
		p.prospectiveImageBudget(id, f.width*f.height) > maxImagePlacementPixels {
		return
	}
	src := a.frame(a.current)
	if src == nil {
		return
	}
	if p.prospectiveImageBudget(id, animationPixels(src)) > maxImagePlacementPixels {
		// Do not keep a decoded frame that would exceed the shared budget.
		if f.width > 0 || f.height > 0 || len(f.data) > 0 {
			f.src = nil
		}
		return
	}
	a.generation++
	for i := range a.frames {
		if i != a.current && i != 0 {
			a.frames[i].src = nil
		}
	}
	for i := range p.images {
		if p.images[i].imageID != id {
			continue
		}
		p.images[i].src = src
		p.images[i].generation = a.generation
	}
	p.imagePixels = placementPixels(p.images)
	p.invalidateMedia()
}

func (p *paneState) animationSource(id uint32, fallback image.Image) image.Image {
	a := p.animations[id]
	if a != nil {
		if src := a.frame(a.current); src != nil {
			return src
		}
	}
	return fallback
}

func (p *paneState) animationGeneration(id uint32) uint32 {
	if a := p.animations[id]; a != nil {
		return a.generation
	}
	return 0
}

type virtualImageKey struct {
	id, placement uint32
}

type virtualImage struct {
	id, placement uint32
	src           image.Image
	cols, rows    int
}

func (p *paneState) handleVirtualImage(ev *vt.ImageEvent) {
	if ev.ID == 0 || ev.Cols < 1 || ev.Rows < 1 {
		return
	}
	key := virtualImageKey{id: ev.ID, placement: ev.PlacementID}
	old, replacing := p.virtual[key]
	if !replacing && len(p.images)+len(p.virtual) >= maxImagePlacements {
		return
	}
	claim, ok := imagePixelClaim(ev)
	if !ok {
		return
	}
	declared := int(claim)
	oldPixels := 0
	if replacing {
		oldPixels = animationPixels(old.src)
	}
	if p.imageBudgetPixels()-oldPixels+declared > maxImagePlacementPixels {
		return
	}
	src, ok := decodeInlineImage(ev)
	if !ok {
		slog.Debug("virtual image decode failed", "format", ev.Format, "bytes", len(ev.Data))
		return
	}
	pixels := animationPixels(src)
	if pixels > maxDecodedImagePixels || p.imageBudgetPixels()-oldPixels+pixels > maxImagePlacementPixels {
		return
	}
	if p.virtual == nil {
		p.virtual = make(map[virtualImageKey]virtualImage)
	}
	if replacing {
		p.virtualPixels -= oldPixels
	}
	p.virtual[key] = virtualImage{
		id: ev.ID, placement: ev.PlacementID, src: src,
		cols: ev.Cols, rows: ev.Rows,
	}
	p.virtualPixels += pixels
	p.invalidateMedia()
}

func (p *paneState) deleteVirtual(id, placement uint32) {
	if id == 0 {
		return
	}
	for key, v := range p.virtual {
		if key.id == id && (placement == 0 || key.placement == placement) {
			p.virtualPixels -= animationPixels(v.src)
			delete(p.virtual, key)
		}
	}
	p.viewportDirty = true
}

func (p *paneState) renderVirtualImages() []render.VirtualImage {
	if len(p.virtual) == 0 {
		return nil
	}
	out := make([]render.VirtualImage, 0, len(p.virtual))
	for _, v := range p.virtual {
		out = append(out, render.VirtualImage{
			ID: v.id, PlacementID: v.placement, Src: v.src,
			Cols: v.cols, Rows: v.rows,
		})
	}
	return out
}

// tickAnimations advances terminal-driven kitty animations for a visible pane
// and schedules the next repaint. Hidden tabs are not ticked; when they become
// visible the loop catches up (bounded to avoid a long stall after a pause).
func (p *paneState) tickAnimations(gtx layout.Context) {
	now := gtx.Now
	for id, anim := range p.animations {
		if anim.play != 2 && anim.play != 3 || len(anim.frames) < 2 {
			continue
		}
		if !p.hasPlacementFor(id) {
			continue
		}
		if anim.next.IsZero() {
			anim.next = now.Add(anim.delay())
		}
		changed := false
		for steps := 0; steps < 64 && !anim.next.IsZero() && !now.Before(anim.next); steps++ {
			switch {
			case anim.current+1 < len(anim.frames):
				anim.current++
			case anim.play == 2:
				// Loading mode: wait at the last frame for more data.
				anim.next = time.Time{}
			default:
				if anim.loop > 1 {
					anim.loopsDone++
					if anim.loopsDone >= anim.loop-1 {
						anim.play = 1
						anim.next = time.Time{}
						break
					}
				}
				anim.current = 0
			}
			if anim.next.IsZero() {
				break
			}
			changed = true
			anim.next = now.Add(anim.delay())
		}
		if changed {
			p.refreshAnimation(id)
		}
		if !anim.next.IsZero() {
			gtx.Execute(op.InvalidateCmd{At: anim.next})
		}
	}
}
