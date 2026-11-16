package ui

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"github.com/kiltum/term/internal/render"
	"github.com/kiltum/term/vt"
)

func TestHandleImageEventRGBA(t *testing.T) {
	a := newTestApp()
	a.handleImageEvent(&vt.ImageEvent{
		Action:        vt.ImagePut,
		ID:            1,
		Data:          []byte{255, 10, 20, 255, 0, 200, 30, 255, 5, 6, 240, 255, 9, 9, 9, 128},
		Format:        "rgba",
		Width:         2,
		Height:        2,
		DisplayWidth:  20,
		DisplayHeight: 40,
		Cols:          2,
		Rows:          2,
		Column:        3,
		DocumentRow:   7,
	})
	if len(a.images) != 1 {
		t.Fatalf("images = %d", len(a.images))
	}
	p := a.images[0]
	if p.row != 7 || p.col != 3 || p.cols != 2 || p.rows != 2 || p.width != 20 || p.height != 40 {
		t.Fatalf("placement = %#v", p)
	}
	if got := p.src.At(0, 0).(color.NRGBA); got.R != 255 || got.G != 10 || got.B != 20 {
		t.Fatalf("pixel = %#v", got)
	}
	if !a.viewportDirty {
		t.Fatal("placement did not request a repaint")
	}

	a.handleImageEvent(&vt.ImageEvent{Action: vt.ImageDelete, ID: 1})
	if len(a.images) != 0 {
		t.Fatalf("delete left %d images", len(a.images))
	}
}

func TestHandleImageEventPNGAndReplace(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	src.SetNRGBA(0, 0, color.NRGBA{R: 1, G: 2, B: 3, A: 255})
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, src); err != nil {
		t.Fatal(err)
	}
	a := newTestApp()
	ev := &vt.ImageEvent{
		Action: vt.ImagePut, ID: 4, PlacementID: 9,
		Data: encoded.Bytes(), Format: "auto",
		Width: 2, Height: 2, DisplayWidth: 2, DisplayHeight: 2,
		Cols: 1, Rows: 1,
	}
	a.handleImageEvent(ev)
	a.handleImageEvent(ev)
	if len(a.images) != 1 {
		t.Fatalf("same image/placement stored twice: %d", len(a.images))
	}
	if _, ok := decodeInlineImage(ev); !ok {
		t.Fatal("decode failed")
	}
}

// An image whose declared dimensions exceed the pixel budget is rejected
// before decoding and without evicting the placements already on screen.
func TestHandleImageEventRejectsOverBudgetBeforeDecode(t *testing.T) {
	a := newTestApp()
	a.handleImageEvent(&vt.ImageEvent{
		Action: vt.ImagePut, Format: "rgba",
		Data: []byte{1, 2, 3, 255}, Width: 1, Height: 1,
		DisplayWidth: 1, DisplayHeight: 1, Cols: 1, Rows: 1,
	})
	if len(a.images) != 1 {
		t.Fatalf("setup images = %d", len(a.images))
	}
	a.handleImageEvent(&vt.ImageEvent{
		Action: vt.ImagePut, Format: "auto",
		Data: []byte("not an image"), Width: 20000, Height: 20000,
		DisplayWidth: 1, DisplayHeight: 1, Cols: 1, Rows: 1,
	})
	if len(a.images) != 1 {
		t.Fatalf("rejected image changed placements: %d", len(a.images))
	}
}

func TestDecodeInlineImageRGB(t *testing.T) {
	src, ok := decodeInlineImage(&vt.ImageEvent{
		Format: "rgb", Data: []byte{255, 0, 0, 0, 255, 0},
		Width: 2, Height: 1,
	})
	if !ok {
		t.Fatal("rgb decode failed")
	}
	if got := src.At(0, 0).(color.NRGBA); got.R != 255 || got.A != 255 {
		t.Fatalf("red = %#v", got)
	}
	if got := src.At(1, 0).(color.NRGBA); got.G != 255 || got.A != 255 {
		t.Fatalf("green = %#v", got)
	}
}

func TestRenderImagesMapsEvictedRows(t *testing.T) {
	a := newTestApp()
	a.images = []imagePlacement{{key: 1, row: 20, col: 2, cols: 3, rows: 4}}
	sc := vt.New(2, 3)
	sc.SetScrollback(1)
	// No scrollback growth: monotonic row 20 is retained row 20.
	if got := a.renderImages(sc, 0); len(got) != 1 || got[0].Row != 20 {
		t.Fatalf("no eviction = %#v", got)
	}
	// Scroll three times with a one-line scrollback: the first line is
	// retained, later pushes evict it, so one monotonic row is lost.
	sc.Write([]byte("\n\n\n\n"))
	sb := sc.ScrollbackLen()
	evicted := sc.ScrollbackTotal() - sb
	if evicted == 0 {
		t.Fatalf("test did not evict: total=%d retained=%d", sc.ScrollbackTotal(), sb)
	}
	if got := a.renderImages(sc, sb); len(got) != 1 || got[0].Row != 20-evicted {
		t.Fatalf("evicted = %#v, want row %d", got, 20-evicted)
	}
}

func TestImagePipelineRendersPixels(t *testing.T) {
	// A 2x2 red PNG fed through the real OSC 1337 parser and UI decoder, then
	// composited by the renderer.
	src := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			src.SetNRGBA(x, y, color.NRGBA{R: 240, G: 10, B: 20, A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, src); err != nil {
		t.Fatal(err)
	}
	screen := vt.New(8, 4)
	r, err := render.New(16)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	cw, ch := r.CellSize()
	screen.SetCellSize(cw, ch)
	seq := "\x1b]1337;File=inline=1;width=2:" + base64.StdEncoding.EncodeToString(encoded.Bytes()) + "\a"
	screen.Write([]byte(seq))
	events := screen.DrainEvents()
	if len(events) != 1 || events[0].Kind != vt.EventImage || events[0].Image == nil {
		t.Fatalf("events = %#v", events)
	}
	a := newTestApp()
	a.handleImageEvent(events[0].Image)
	if len(a.images) != 1 {
		t.Fatalf("placements = %d", len(a.images))
	}
	r.Resize(8*cw, 4*ch)
	r.Draw(screen, vt.Damage{Full: true}, render.View{Images: a.renderImages(screen, screen.ScrollbackLen())})
	got := r.Image().RGBAAt(cw+cw/2, ch/2)
	if got.R < 200 || got.G > 80 || got.B > 80 {
		t.Fatalf("pipeline pixel = %#v, want red", got)
	}
}

func TestHandleImageMove(t *testing.T) {
	a := newTestApp()
	a.images = []imagePlacement{{key: 7, row: 3, col: 2, src: image.NewNRGBA(image.Rect(0, 0, 1, 1))}}
	a.handleImageEvent(&vt.ImageEvent{Action: vt.ImageMove, Key: 7, DocumentRow: 9, Column: 4})
	if len(a.images) != 1 || a.images[0].row != 9 || a.images[0].col != 4 {
		t.Fatalf("moved placement = %#v", a.images)
	}
	a.handleImageEvent(&vt.ImageEvent{Action: vt.ImageMove, Key: 7, DocumentRow: -1, Column: 0})
	if len(a.images) != 1 || a.images[0].row != -1 {
		t.Fatalf("negative move = %#v", a.images)
	}
	a.handleImageEvent(&vt.ImageEvent{Action: vt.ImageDelete, Key: 7})
	if len(a.images) != 0 {
		t.Fatalf("keyed delete kept %#v", a.images)
	}
}

func TestRenderImagesKeepsNegativeMonotonicRows(t *testing.T) {
	sc := vt.New(20, 4)
	sc.SetCellSize(1, 1)
	sc.SetScrollback(100)
	sc.Write([]byte(strings.Repeat("a", 25)))
	for i := 0; i < 6; i++ {
		sc.Write([]byte("\r\n"))
	}
	sc.Resize(10, 4)
	if sc.ScrollbackLen() <= sc.ScrollbackTotal() {
		t.Fatalf("test did not produce a negative eviction: retained=%d total=%d",
			sc.ScrollbackLen(), sc.ScrollbackTotal())
	}
	a := newTestApp()
	a.images = []imagePlacement{{key: 1, row: -1, col: 0, src: image.NewNRGBA(image.Rect(0, 0, 1, 1))}}
	images := a.renderImages(sc, sc.ScrollbackLen())
	if len(images) != 1 {
		t.Fatalf("images = %#v", images)
	}
	evicted := sc.ScrollbackTotal() - sc.ScrollbackLen()
	if want := -1 - evicted; images[0].Row != want {
		t.Fatalf("mapped row = %d, want %d (evicted=%d)", images[0].Row, want, evicted)
	}
}

func TestSixelEventReachesImagePipeline(t *testing.T) {
	sc := vt.New(10, 2)
	// A two-column red sixel band: define register 1 as red, select it, then
	// paint two full-height columns.
	sc.Write([]byte("\x1bPq#1;2;100;0;0#1~~\x1b\\"))
	var ev *vt.ImageEvent
	for _, e := range sc.DrainEvents() {
		if e.Kind == vt.EventImage && e.Image != nil {
			ev = e.Image
		}
	}
	if ev == nil {
		t.Fatal("sixel produced no image event")
	}
	if ev.Format != "rgba" || ev.Width != 2 || ev.Height != 6 || len(ev.Data) != 2*6*4 {
		t.Fatalf("sixel event = %+v", ev)
	}
	a := newTestApp()
	a.handleImageEvent(ev)
	if len(a.images) != 1 {
		t.Fatalf("placements = %d, want 1", len(a.images))
	}
	if got := a.images[0].src.Bounds().Size(); got != (image.Point{X: 2, Y: 6}) {
		t.Fatalf("decoded size = %v", got)
	}
}

func TestKittyAnimationUpdatesPlacement(t *testing.T) {
	p := newTestApp().paneState
	red := []byte{255, 0, 0, 255}
	blue := []byte{0, 0, 255, 255}
	p.handleImageEvent(&vt.ImageEvent{
		Action: vt.ImagePut, ID: 9, Key: 1, Format: "rgba",
		Data: red, Width: 1, Height: 1, DisplayWidth: 1, DisplayHeight: 1,
		Cols: 1, Rows: 1,
	})
	if len(p.images) != 1 || len(p.animations) != 1 {
		t.Fatalf("root: images=%d animations=%d", len(p.images), len(p.animations))
	}
	p.handleImageEvent(&vt.ImageEvent{
		Action: vt.ImageFrame, ID: 9, Format: "rgba", Data: blue,
		Width: 1, Height: 1, ImageWidth: 1, ImageHeight: 1,
		Frame: 2, FrameGap: 40,
	})
	p.handleImageEvent(&vt.ImageEvent{
		Action: vt.ImageAnimate, ID: 9, Play: 3, Loop: 1, CurrentFrame: 2,
	})
	src := p.images[0].src
	if src == nil {
		t.Fatal("placement has no source")
	}
	r, g, b, _ := src.At(0, 0).RGBA()
	if r>>8 != 0 || g>>8 != 0 || b>>8 != 255 {
		t.Fatalf("placement did not advance to the blue frame: %d,%d,%d", r>>8, g>>8, b>>8)
	}
	if p.images[0].generation == 0 {
		t.Fatal("animation did not bump the placement generation")
	}
	if p.animations[9].play != 3 {
		t.Fatalf("play state = %d, want 3", p.animations[9].play)
	}
}

func TestKittyAnimationDeleteClearsFrames(t *testing.T) {
	p := newTestApp().paneState
	p.handleImageEvent(&vt.ImageEvent{
		Action: vt.ImagePut, ID: 10, Key: 1, Format: "rgba",
		Data: []byte{255, 255, 255, 255}, Width: 1, Height: 1,
		DisplayWidth: 1, DisplayHeight: 1, Cols: 1, Rows: 1,
	})
	p.handleImageEvent(&vt.ImageEvent{Action: vt.ImageDelete, ID: 10})
	if len(p.animations) != 0 || len(p.images) != 0 {
		t.Fatalf("animation survived image delete: anim=%d images=%d", len(p.animations), len(p.images))
	}
}

func TestVirtualPlaceholderRenders(t *testing.T) {
	const ph = "\U0010EEEE"
	sc := vt.New(8, 3)
	sc.SetCellSize(1, 1)
	red := base64.StdEncoding.EncodeToString([]byte{
		255, 0, 0, 255, 255, 0, 0, 255,
		255, 0, 0, 255, 255, 0, 0, 255,
	})
	sc.Write([]byte("\x1b_Ga=t,f=32,s=2,v=2,i=42,q=2;" + red + "\x1b\\"))
	sc.Write([]byte("\x1b_Ga=p,U=1,i=42,c=2,r=2,q=2\x1b\\"))
	sc.Write([]byte("\x1b[38;5;42m" + ph + "̅̅" + ph + "̅̍\r\n" +
		ph + "̍̅" + ph + "̍̍"))

	a := newTestApp()
	for _, ev := range sc.DrainEvents() {
		if ev.Kind == vt.EventImage && ev.Image != nil {
			a.handleImageEvent(ev.Image)
		}
	}
	virtual := a.renderVirtualImages()
	if len(virtual) != 1 {
		t.Fatalf("virtual images = %d, want 1", len(virtual))
	}
	r, err := render.New(16)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	cw, ch := r.CellSize()
	r.Resize(8*cw, 3*ch)
	r.Draw(sc, vt.Damage{Full: true}, render.View{VirtualImages: virtual})
	// The placeholder cells must draw red image pixels, not just the theme
	// background.
	redPixels := 0
	for y := 0; y < 2*ch; y++ {
		for x := 0; x < 2*cw; x++ {
			c := r.Image().RGBAAt(x, y)
			if c.R > 200 && c.G < 40 && c.B < 40 {
				redPixels++
			}
		}
	}
	if redPixels == 0 {
		t.Fatal("virtual placeholder drew no image pixels")
	}
}

func TestAnimationTickAdvancesFrame(t *testing.T) {
	p := newTestApp().paneState
	red := []byte{255, 0, 0, 255}
	blue := []byte{0, 0, 255, 255}
	p.handleImageEvent(&vt.ImageEvent{
		Action: vt.ImagePut, ID: 11, Key: 1, Format: "rgba",
		Data: red, Width: 1, Height: 1, DisplayWidth: 1, DisplayHeight: 1,
		Cols: 1, Rows: 1,
	})
	p.handleImageEvent(&vt.ImageEvent{
		Action: vt.ImageFrame, ID: 11, Format: "rgba", Data: blue,
		Width: 1, Height: 1, ImageWidth: 1, ImageHeight: 1,
		Frame: 2, FrameGap: 1000,
	})
	p.handleImageEvent(&vt.ImageEvent{
		Action: vt.ImageAnimate, ID: 11, Play: 3, Loop: 1, CurrentFrame: 1,
	})
	anim := p.animations[11]
	if anim == nil || anim.current != 0 {
		t.Fatalf("animation start = %+v", anim)
	}
	anim.next = time.Now().Add(-time.Second)
	var ops op.Ops
	p.tickAnimations(layout.Context{Ops: &ops, Now: time.Now()})
	if anim.current != 1 {
		t.Fatalf("current frame after tick = %d, want 1", anim.current)
	}
	r, g, b, _ := p.images[0].src.At(0, 0).RGBA()
	if r>>8 != 0 || g>>8 != 0 || b>>8 != 255 {
		t.Fatalf("placement did not show the blue frame: %d,%d,%d", r>>8, g>>8, b>>8)
	}
}

// A kitty animation stream (using an image number, as kitty's icat does) must
// reach the renderer as distinct frames. The placement id is reused, so the
// scaled-image cache has to see the generation change.
func TestAnimationStreamRendersEachFrame(t *testing.T) {
	red := base64.StdEncoding.EncodeToString([]byte{
		255, 0, 0, 255, 255, 0, 0, 255,
		255, 0, 0, 255, 255, 0, 0, 255,
	})
	blue := base64.StdEncoding.EncodeToString([]byte{
		0, 0, 255, 255, 0, 0, 255, 255,
		0, 0, 255, 255, 0, 0, 255, 255,
	})
	sc := vt.New(4, 2)
	r, err := render.New(16)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	cw, ch := r.CellSize()
	sc.SetCellSize(cw, ch)
	r.Resize(4*cw, 2*ch)

	sc.Write([]byte("\x1b_Ga=T,f=32,s=2,v=2,I=13,q=2;" + red + "\x1b\\"))
	sc.Write([]byte("\x1b_Ga=a,I=13,r=1,z=1000,q=2\x1b\\"))
	sc.Write([]byte("\x1b_Ga=f,f=32,s=2,v=2,I=13,z=1000,q=2;" + blue + "\x1b\\"))
	sc.Write([]byte("\x1b_Ga=a,I=13,s=3,v=1,q=2\x1b\\"))

	p := newTestApp().paneState
	for _, ev := range sc.DrainEvents() {
		if ev.Kind == vt.EventImage && ev.Image != nil {
			p.handleImageEvent(ev.Image)
		}
	}
	if len(p.images) != 1 || len(p.animations) != 1 {
		t.Fatalf("stream state: images=%d animations=%d", len(p.images), len(p.animations))
	}
	draw := func() color.RGBA {
		r.Draw(sc, vt.Damage{Full: true}, render.View{
			Images: p.renderImages(sc, sc.ScrollbackLen()),
		})
		return r.Image().RGBAAt(1, 1)
	}

	if got := draw(); got.R < 200 || got.G > 80 || got.B > 80 {
		t.Fatalf("first frame pixel = %#v, want red", got)
	}
	p.animations[p.images[0].imageID].next = time.Now().Add(-time.Second)
	var ops op.Ops
	p.tickAnimations(layout.Context{Ops: &ops, Now: time.Now()})
	if got := draw(); got.B < 200 || got.R > 80 || got.G > 80 {
		t.Fatalf("second frame pixel = %#v, want blue", got)
	}
}

// Every ImagePut with an id records a decoded root. When the placement budget
// evicts old images, their roots must be pruned or the decoded-pixel budget is
// bypassed indefinitely.
func TestAnimationsPrunedWithPlacementBudget(t *testing.T) {
	p := newTestApp().paneState
	total := maxImagePlacements + 8
	for id := uint32(1); id <= uint32(total); id++ {
		p.handleImageEvent(&vt.ImageEvent{
			Action: vt.ImagePut, ID: id, PlacementID: 1, Format: "rgba",
			Data: []byte{1, 2, 3, 255}, Width: 1, Height: 1,
			DisplayWidth: 1, DisplayHeight: 1, Cols: 1, Rows: 1,
		})
	}
	if len(p.images) != maxImagePlacements {
		t.Fatalf("placements = %d, want %d", len(p.images), maxImagePlacements)
	}
	if len(p.animations) != len(p.images) {
		t.Fatalf("animations = %d, want %d (referenced set)", len(p.animations), len(p.images))
	}
	referenced := make(map[uint32]bool, len(p.images))
	for _, pl := range p.images {
		referenced[pl.imageID] = true
		if p.animations[pl.imageID] == nil {
			t.Fatalf("placement image %d has no animation root", pl.imageID)
		}
	}
	for id := range p.animations {
		if !referenced[id] {
			t.Fatalf("animation root %d has no placement", id)
		}
	}
	if _, ok := p.animations[1]; ok {
		t.Fatal("evicted image 1 kept its decoded root")
	}
}

func TestDeleteByPlacementPrunesAnimation(t *testing.T) {
	p := newTestApp().paneState
	p.handleImageEvent(&vt.ImageEvent{
		Action: vt.ImagePut, ID: 7, PlacementID: 2, Format: "rgba",
		Data: []byte{9, 9, 9, 255}, Width: 1, Height: 1,
		DisplayWidth: 1, DisplayHeight: 1, Cols: 1, Rows: 1,
	})
	if len(p.images) != 1 || p.animations[7] == nil {
		t.Fatalf("setup: images=%d animations=%d", len(p.images), len(p.animations))
	}
	p.handleImageEvent(&vt.ImageEvent{Action: vt.ImageDelete, ID: 7, PlacementID: 2})
	if len(p.images) != 0 {
		t.Fatalf("images = %d after delete by placement", len(p.images))
	}
	if _, ok := p.animations[7]; ok {
		t.Fatal("delete by placement kept the animation root")
	}
}

// Virtual-only image state still draws pixels, so clearing it must invalidate
// the viewport even though there is no regular placement.
func TestClearImagesInvalidatesVirtualOnly(t *testing.T) {
	p := newTestApp().paneState
	p.virtual = map[virtualImageKey]virtualImage{
		{id: 1}: {id: 1, src: image.NewNRGBA(image.Rect(0, 0, 1, 1)), cols: 1, rows: 1},
	}
	p.virtualPixels = 1
	p.viewportDirty = false

	p.clearImages()

	if !p.viewportDirty {
		t.Fatal("clearing virtual-only images did not invalidate the viewport")
	}
	if len(p.virtual) != 0 || p.virtualPixels != 0 {
		t.Fatalf("virtual state survived: %d/%d", len(p.virtual), p.virtualPixels)
	}
}

func TestClearImagesNoopWhenEmpty(t *testing.T) {
	p := newTestApp().paneState
	p.viewportDirty = false
	p.clearImages()
	if p.viewportDirty {
		t.Fatal("clearing empty image state invalidated the viewport")
	}
}
