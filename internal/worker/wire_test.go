package worker

import (
	"testing"

	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/vt"
)

func TestWorkerFullRoundTrip(t *testing.T) {
	p := startPane(t, "printf '\\033]2;wire\\033\\\\\\033[4 q\\033]4;1;rgb:11/22/33\\033\\\\hello'", 3)
	waitExit(t, p)
	f := p.TakeFrame(true)
	f.CellW, f.CellH = 8, 16
	msg := f.WorkerFull(9)
	payload, err := msg.Encode()
	if err != nil {
		t.Fatal(err)
	}
	got, err := protocol.DecodeWorkerFull(payload)
	if err != nil {
		t.Fatal(err)
	}
	if got.PaneID != 42 || got.Snapshot.Generation != 9 || got.Snapshot.State.Title != "wire" {
		t.Fatalf("decoded full = %+v", got)
	}
	if got.Snapshot.FirstDocRow != uint64(f.Scrollback) || got.Snapshot.State.CellPx != (protocol.CellSize{W: 8, H: 16}) {
		t.Fatalf("snapshot header = %+v", got.Snapshot)
	}
	if len(got.Snapshot.Rows) != f.Rows {
		t.Fatalf("rows = %d, want %d", len(got.Snapshot.Rows), f.Rows)
	}
	if !got.Snapshot.State.CursorOverrides.HasStyle || !got.Snapshot.State.Colors.PaletteSet[1] {
		t.Fatalf("overrides lost: %+v %+v", got.Snapshot.State.CursorOverrides, got.Snapshot.State.Colors.PaletteSet[1])
	}
	// Find the hello text in the decoded rows.
	found := false
	for _, row := range got.Snapshot.Rows {
		for _, c := range row.Cells {
			if c.Rune == 'h' {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("cell content was not preserved")
	}
}

func TestWorkerDamageAndHistory(t *testing.T) {
	p := startPane(t, "printf '1\\n2\\n3\\n4\\n5\\n'", 2)
	waitExit(t, p)
	f := p.TakeFrame(true)
	if f.Scrollback < 1 {
		t.Fatalf("scrollback = %d", f.Scrollback)
	}
	damage := f.WorkerDamage(1)
	payload, err := damage.Encode()
	if err != nil {
		t.Fatal(err)
	}
	got, err := protocol.DecodeWorkerDamage(payload)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Damage.Rows) != f.Rows || got.Damage.Generation != 1 {
		t.Fatalf("damage = %+v", got.Damage)
	}
	h, err := p.TakeHistory(0, f.Scrollback)
	if err != nil {
		t.Fatal(err)
	}
	rows := h.WorkerRows(42, 7)
	payload, err = rows.Encode()
	if err != nil {
		t.Fatal(err)
	}
	hist, err := protocol.DecodeWorkerRows(payload)
	if err != nil {
		t.Fatal(err)
	}
	if hist.RequestID != 7 || hist.History.FirstDocRow != 0 || len(hist.History.Rows) != f.Scrollback {
		t.Fatalf("history = %+v", hist)
	}
}

func TestProtocolEventMapping(t *testing.T) {
	ev, ok := ProtocolEvent(vt.Event{Kind: vt.EventTitle, Text: "t"}, 0)
	if !ok || ev.Kind != protocol.EventTitle || ev.Text != "t" {
		t.Fatalf("title = %+v %v", ev, ok)
	}
	ev, ok = ProtocolEvent(vt.Event{Kind: vt.EventClipboard, Selection: "c", Data: "aGk="}, 12)
	if !ok || ev.Kind != protocol.EventClipboard || ev.RequestID != 12 || ev.Data != "aGk=" {
		t.Fatalf("clipboard = %+v %v", ev, ok)
	}
	image, ok := ProtocolEvent(vt.Event{Kind: vt.EventImage, Image: &vt.ImageEvent{
		Action: vt.ImagePut, Key: 3, ID: 4, PlacementID: 5, Format: "png", Data: []byte("x"),
		Width: 10, Height: 20, Cols: 2, Rows: 1, DocumentRow: 7, Z: -1,
	}}, 0)
	if !ok || image.Kind != protocol.EventImage || image.Image == nil ||
		image.Image.Key != 3 || image.Image.ID != 4 || image.Image.DocumentRow != 7 || image.Image.Z != -1 {
		t.Fatalf("image = %+v %v", image, ok)
	}
}
