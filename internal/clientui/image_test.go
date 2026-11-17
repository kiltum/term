package clientui

import (
	"testing"

	"github.com/kiltum/term/internal/presentation"
	"github.com/kiltum/term/vt"
)

func rgbaEvent(action vt.ImageAction) *vt.ImageEvent {
	return &vt.ImageEvent{
		Action: action,
		Key:    1,
		Format: "rgba",
		Width:  1, Height: 1,
		DisplayWidth: 8, DisplayHeight: 16,
		Cols: 1, Rows: 1,
		Column: 0, DocumentRow: 5,
		Data: []byte{0xff, 0, 0, 0xff},
	}
}

func TestImagePlacementAndDocumentMapping(t *testing.T) {
	p := newPaneState(1, newClientState(&fakeConn{}, presentationOptions()).colors)
	invalidated := 0
	p.invalidate = func() { invalidated++ }
	p.mirror.SetScrollback(2)
	p.mirror.SetScrollbackTotal(5)

	p.handleImageEvent(rgbaEvent(vt.ImagePut))
	if len(p.images) != 1 || p.images[0].src == nil {
		t.Fatalf("placements = %+v", p.images)
	}
	if invalidated == 0 || !p.viewportDirty {
		t.Fatal("image placement did not request a repaint")
	}
	rendered := p.renderImages(p.mirror)
	if len(rendered) != 1 {
		t.Fatalf("rendered = %d", len(rendered))
	}
	// Five pushes with two retained rows evict three, so the image moves from
	// monotonic row 5 to retained document row 2.
	if rendered[0].Row != 2 {
		t.Fatalf("image row = %d, want 2", rendered[0].Row)
	}
	if rendered[0].Src == nil || rendered[0].Cols != 1 {
		t.Fatalf("render image = %+v", rendered[0])
	}

	p.handleImageEvent(&vt.ImageEvent{Action: vt.ImageDelete, Key: 1})
	if len(p.images) != 0 {
		t.Fatal("delete did not remove the placement")
	}
}

func TestVirtualImage(t *testing.T) {
	p := newPaneState(1, newClientState(&fakeConn{}, presentationOptions()).colors)
	ev := rgbaEvent(vt.ImageVirtual)
	ev.ID, ev.PlacementID = 10, 4
	ev.Cols, ev.Rows = 2, 2
	p.handleImageEvent(ev)
	virtual := p.renderVirtualImages()
	if len(virtual) != 1 || virtual[0].ID != 10 || virtual[0].PlacementID != 4 || virtual[0].Src == nil {
		t.Fatalf("virtual = %+v", virtual)
	}
	p.handleImageEvent(&vt.ImageEvent{Action: vt.ImageDelete, ID: 10, PlacementID: 4})
	if len(p.renderVirtualImages()) != 0 {
		t.Fatal("delete did not remove the virtual image")
	}
}

func TestImageClearOnDeleteAll(t *testing.T) {
	p := newPaneState(1, newClientState(&fakeConn{}, presentationOptions()).colors)
	p.handleImageEvent(rgbaEvent(vt.ImagePut))
	ev := rgbaEvent(vt.ImageVirtual)
	ev.ID = 3
	p.handleImageEvent(ev)
	p.handleImageEvent(&vt.ImageEvent{Action: vt.ImageDeleteAll})
	if len(p.images) != 0 || len(p.virtual) != 0 {
		t.Fatalf("images=%d virtual=%d after delete-all", len(p.images), len(p.virtual))
	}
}

// presentationOptions returns plain defaults for image tests.
func presentationOptions() presentation.Options { return presentation.Options{FontSize: 14} }
