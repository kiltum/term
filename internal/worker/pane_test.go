package worker

import (
	"testing"
	"time"

	"github.com/kiltum/term/internal/session"
	"github.com/kiltum/term/vt"
)

func startPane(t *testing.T, script string, cols, rows int) *Pane {
	t.Helper()
	p, err := Start(Config{PaneID: 42, Session: session.Config{
		Name: "/bin/sh",
		Args: []string{"-c", script},
		Cols: cols,
		Rows: rows,
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func waitExit(t *testing.T, p *Pane) {
	t.Helper()
	select {
	case <-p.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("child did not exit")
	}
}

func firstText(f *Frame) rune {
	for _, row := range f.UpdateRows {
		for _, c := range row.Cells {
			if c.Rune != 0 {
				return c.Rune
			}
		}
	}
	return 0
}

func TestTakeFrameFullStateAndEvents(t *testing.T) {
	p := startPane(t, "printf '\\033]2;hello\\033\\\\\\033[4 q\\033]4;1;rgb:11/22/33\\033\\\\x'", 10, 3)
	waitExit(t, p)

	f := p.TakeFrame(true)
	if f.PaneID != 42 || f.Cols != 10 || f.Rows != 3 {
		t.Fatalf("frame header = %+v", f)
	}
	if !f.Damage.Full || len(f.UpdateRows) != 3 {
		t.Fatalf("full frame = damage %+v rows %d", f.Damage, len(f.UpdateRows))
	}
	if got := firstText(f); got != 'x' {
		t.Fatalf("first text = %q", got)
	}
	if f.Title != "hello" {
		t.Fatalf("title = %q", f.Title)
	}
	if !f.CursorOverrides.HasStyle || !f.CursorOverrides.HasBlink || f.CursorOverrides.Style != vt.CursorUnderline {
		t.Fatalf("cursor override = %+v", f.CursorOverrides)
	}
	if !f.Colors.PaletteSet[1] || f.Colors.Palette[1] != vt.RGBColor(0x11, 0x22, 0x33) {
		t.Fatalf("palette override = %+v", f.Colors.PaletteSet[1])
	}
	foundTitle := false
	for _, ev := range f.Events {
		if ev.Kind == vt.EventTitle && ev.Text == "hello" {
			foundTitle = true
		}
	}
	if !foundTitle {
		t.Fatalf("title event missing: %+v", f.Events)
	}

	// A second call without output still carries state but no row damage.
	next := p.TakeFrame(false)
	if len(next.UpdateRows) != 0 {
		t.Fatalf("unexpected damage rows: %+v", next.UpdateRows)
	}
	if next.Title != "hello" {
		t.Fatalf("state was not carried: %q", next.Title)
	}
}

func TestTakeHistory(t *testing.T) {
	p := startPane(t, "printf '1\\n2\\n3\\n4\\n5\\n'", 10, 2)
	waitExit(t, p)
	f := p.TakeFrame(true)
	if f.Scrollback < 1 {
		t.Fatalf("scrollback = %d", f.Scrollback)
	}
	h, err := p.TakeHistory(0, f.Scrollback)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Rows) != f.Scrollback {
		t.Fatalf("history rows = %d, scrollback = %d", len(h.Rows), f.Scrollback)
	}
	if got := h.Rows[0][0].Rune; got != '1' {
		t.Fatalf("oldest history cell = %q", got)
	}
	if _, err := p.TakeHistory(0, 0); err == nil {
		t.Fatal("zero history count accepted")
	}
}
