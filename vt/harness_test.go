package vt

import (
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite golden files")

// term wraps a Screen and accumulates replies across multiple writes.
type term struct {
	s       *Screen
	replies []byte
}

func newTerm(cols, rows int) *term { return &term{s: New(cols, rows)} }

func (t *term) write(s string) { t.writeBytes([]byte(s)) }

func (t *term) writeBytes(p []byte) {
	t.replies = append(t.replies, t.s.Write(p)...)
}

func (t *term) line(y int) string {
	return strings.TrimRight(rowText(t.s, y), " ")
}

func (t *term) scrollLine(i int) string {
	line := t.s.scrollback.at(i)
	if line == nil {
		return ""
	}
	return strings.TrimRight(cellsText(t.s, line.Cells), " ")
}

func (t *term) dump() string { return dumpScreen(t.s, t.replies) }

func rowText(s *Screen, y int) string { return cellsText(s, s.Row(y)) }

func cellsText(s *Screen, cells []Cell) string {
	var b strings.Builder
	for _, c := range cells {
		if c.Width == 0 {
			continue
		}
		b.WriteString(s.CellText(c))
	}
	return b.String()
}

func dumpScreen(s *Screen, replies []byte) string {
	var b strings.Builder
	cols, rows := s.Size()
	fmt.Fprintf(&b, "size %dx%d\n", cols, rows)

	c := s.Cursor()
	fmt.Fprintf(&b, "cursor x=%d y=%d visible=%t style=%d blink=%t\n",
		c.X, c.Y, c.Visible, c.Style, c.Blink)

	m := s.Modes()
	fmt.Fprintf(&b, "modes appcursor=%t appkeypad=%t reverse=%t origin=%t wrap=%t insert=%t newline=%t alt=%t bracket=%t focus=%t sync=%t grapheme=%t mouse=%d enc=%d meta=%t altesc=%t modify=%d kitty=%d\n",
		m.ApplicationCursor, m.ApplicationKeypad, m.ReverseVideo, m.Origin,
		m.AutoWrap, m.Insert, m.NewLineMode, m.AlternateScreen, m.BracketedPaste,
		m.FocusEvents, m.SynchronizedOutput, m.GraphemeClustering,
		m.MouseMode, m.MouseEncoding, m.MetaSendsEscape, m.AltSendsEscape,
		m.ModifyOtherKeys, m.KittyKeyboardFlags)

	fmt.Fprintf(&b, "title %q icon %q cwd %q\n", s.title, s.iconTitle, s.cwd)

	for y := 0; y < rows; y++ {
		fmt.Fprintf(&b, "row %d %q wrapped=%t prompt=%d\n",
			y, rowText(s, y), s.RowWrapped(y), s.RowPrompt(y))
	}

	fmt.Fprintf(&b, "scrollback %d\n", s.ScrollbackLen())
	for i := 0; i < s.ScrollbackLen(); i++ {
		fmt.Fprintf(&b, "sb %d %q\n", i, cellsText(s, s.ScrollbackRow(i)))
	}

	fmt.Fprintf(&b, "events %d\n", len(s.events))
	if programs := s.ProgramStatuses(); len(programs) > 0 {
		fmt.Fprintf(&b, "programs %d\n", len(programs))
		for _, p := range programs {
			fmt.Fprintf(&b, "program id=%q state=%s kind=%q progress=%d app=%q title=%q msg=%q\n",
				p.ID, p.State, p.Kind, p.Progress, p.App, p.Title, p.Msg)
		}
	}
	for _, e := range s.events {
		switch e.Kind {
		case EventTitle:
			fmt.Fprintf(&b, "event title %q\n", e.Text)
		case EventIconTitle:
			fmt.Fprintf(&b, "event icon %q\n", e.Text)
		case EventBell:
			fmt.Fprintf(&b, "event bell\n")
		case EventCWD:
			fmt.Fprintf(&b, "event cwd %q\n", e.Text)
		case EventNotification:
			fmt.Fprintf(&b, "event notify title=%q body=%q\n", e.Title, e.Body)
		case EventClipboard:
			fmt.Fprintf(&b, "event clipboard sel=%q query=%t data=%q\n", e.Selection, e.Query, e.Data)
		case EventPointerShape:
			fmt.Fprintf(&b, "event pointer %q\n", e.Text)
		case EventFont:
			fmt.Fprintf(&b, "event font %q\n", e.Text)
		case EventPrompt:
			fmt.Fprintf(&b, "event prompt kind=%c exit=%d\n", e.PromptKind, e.ExitCode)
		case EventProgramStatus:
			if e.Program == nil {
				fmt.Fprintf(&b, "event program nil\n")
				continue
			}
			fmt.Fprintf(&b, "event program id=%q state=%s kind=%q progress=%d cleared=%t msg=%q\n",
				e.Program.ID, e.Program.State, e.Program.Kind, e.Program.Progress, e.Program.Cleared, e.Program.Msg)
		case EventImage:
			if e.Image == nil {
				fmt.Fprintf(&b, "event image nil\n")
				continue
			}
			fmt.Fprintf(&b, "event image action=%d id=%d placement=%d data=%d cols=%d rows=%d col=%d row=%d\n",
				e.Image.Action, e.Image.ID, e.Image.PlacementID, len(e.Image.Data),
				e.Image.Cols, e.Image.Rows, e.Image.Column, e.Image.DocumentRow)
		default:
			fmt.Fprintf(&b, "event kind=%d text=%q\n", e.Kind, e.Text)
		}
	}

	fmt.Fprintf(&b, "reply %s\n", hex.EncodeToString(replies))
	return b.String()
}

func checkGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", "golden", filepath.FromSlash(name)+".golden")
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir golden dir: %v", err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatalf("write golden %s: %v", path, err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v (run go test ./vt -update)", path, err)
	}
	if got != string(want) {
		t.Errorf("golden mismatch %s\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}
