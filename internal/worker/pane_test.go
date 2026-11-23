package worker

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kiltum/term/internal/proccwd"
	"github.com/kiltum/term/internal/session"
	"github.com/kiltum/term/vt"
)

func startPane(t *testing.T, script string, rows int) *Pane {
	t.Helper()
	p, err := Start(Config{PaneID: 42, Session: session.Config{
		Name: "/bin/sh",
		Args: []string{"-c", script},
		Cols: 10,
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
	p := startPane(t, "printf '\\033]2;hello\\033\\\\\\033[4 q\\033]4;1;rgb:11/22/33\\033\\\\x'", 3)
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
	p := startPane(t, "printf '1\\n2\\n3\\n4\\n5\\n'", 2)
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

func TestTakePreviewSamplesBottomRows(t *testing.T) {
	p := startPane(t, "printf 'aa\\nbb\\ncc\\ndd'", 4)
	waitExit(t, p)

	pv := p.TakePreview(3, 2)
	if pv.Cols != 3 || pv.Rows != 2 {
		t.Fatalf("preview size = %dx%d, want 3x2", pv.Cols, pv.Rows)
	}
	if len(pv.Lines) != 2 {
		t.Fatalf("preview lines = %d, want 2", len(pv.Lines))
	}
	if got := previewText(pv.Lines[0]); got != "cc" {
		t.Fatalf("line 0 = %q, want the bottom rows", got)
	}
	if got := previewText(pv.Lines[1]); got != "dd" {
		t.Fatalf("line 1 = %q, want dd", got)
	}

	wide := p.TakePreview(1, 4)
	if wide.Cols != 1 || len(wide.Lines[0]) > 1 {
		t.Fatalf("preview did not clamp columns: %dx%d line %d", wide.Cols, wide.Rows, len(wide.Lines[0]))
	}
}

func previewText(cells []vt.Cell) string {
	var out []rune
	for _, c := range cells {
		if c.Width == 0 {
			continue
		}
		if c.Rune == 0 {
			out = append(out, ' ')
			continue
		}
		out = append(out, c.Rune)
	}
	return string(out)
}

func TestProgramStatusProcessExitSendsClearedState(t *testing.T) {
	p := startPane(t, "printf '\033]7501;state=working:app=make\033\\'; sleep 1", 4)
	deadline := time.Now().Add(3 * time.Second)
	seen := false
	for !seen && time.Now().Before(deadline) {
		f := p.TakeFrame(false)
		if f.ProgramChanged && len(f.Programs) == 1 && f.Programs[0].State == vt.ProgramWorking {
			seen = true
		}
	}
	if !seen {
		t.Fatal("working report was not exposed")
	}
	p.ProgramStatusProcessExit()
	f := p.TakeFrame(false)
	if !f.ProgramChanged || len(f.Programs) != 0 {
		t.Fatalf("process exit did not clear records: %+v", f.Programs)
	}
}

// TestResizePixelsMetricsUnderTakeFrame races resizes against frame capture.
// Both the cell metrics and the screen's cell size are written under the
// session lock TakeFrame reads, so the race detector must stay quiet and the
// last frame must report the new metrics.
func TestResizePixelsMetricsUnderTakeFrame(t *testing.T) {
	p := startPane(t, "sleep 2", 3)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				_ = p.TakeFrame(false)
			}
		}
	}()

	var lastW, lastH int
	for i := 0; i < 50; i++ {
		cellW := 8 + i%5
		cellH := 16
		if err := p.ResizePixels(10, 3, 10*cellW, 3*cellH); err != nil {
			t.Fatalf("resize %d: %v", i, err)
		}
		w, h := p.CellSize()
		if w == 0 || h == 0 {
			t.Fatalf("cell metrics were zero during resize %d", i)
		}
		lastW, lastH = cellW, cellH
	}
	close(stop)
	wg.Wait()

	f := p.TakeFrame(true)
	if f.CellW != lastW || f.CellH != lastH {
		t.Fatalf("frame metrics = %dx%d, want %dx%d", f.CellW, f.CellH, lastW, lastH)
	}
}

func TestTakeFrameReportsShellProcessCWD(t *testing.T) {
	if _, err := proccwd.Get(os.Getpid()); err != nil {
		t.Skipf("process cwd unavailable: %v", err)
	}
	dir := t.TempDir()
	want, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	quoted := "'" + strings.ReplaceAll(want, "'", "'\\''") + "'"
	p := startPane(t, "cd "+quoted+" && sleep 5", 3)
	deadline := time.Now().Add(3 * time.Second)
	for {
		f := p.TakeFrame(true)
		if f.CWD == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("frame cwd = %q, want %q", f.CWD, want)
		}
		time.Sleep(300 * time.Millisecond)
	}
}
