package tui

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode"

	"golang.org/x/text/width"

	"github.com/kiltum/term/internal/policy"
	"github.com/kiltum/term/internal/protocol"
)

// pickAct is the outcome of the session picker.
type pickAct uint8

const (
	// pickQuit leaves without attaching.
	pickQuit pickAct = iota
	// pickAttach attaches to the chosen session.
	pickAttach
	// pickNew creates a new session.
	pickNew
)

// picker lists sessions with their state so a fallback client can choose one.
type picker struct {
	sessions []protocol.SessionSummary
	meta     map[protocol.SessionID]protocol.SessionMeta
	index    int
	cols     int
	rows     int
}

func newPicker(sessions []protocol.SessionSummary, meta map[protocol.SessionID]protocol.SessionMeta, cols, rows int) *picker {
	p := &picker{sessions: sessions, meta: meta, cols: cols, rows: rows}
	for i, s := range sessions {
		if s.Controllers == 0 {
			p.index = i
			break
		}
	}
	return p
}

// selected returns the highlighted session.
func (p *picker) selected() protocol.SessionID {
	if p.index < 0 || p.index >= len(p.sessions) {
		return 0
	}
	return p.sessions[p.index].ID
}

// move shifts the selection by delta, wrapping.
func (p *picker) move(delta int) {
	if len(p.sessions) == 0 {
		return
	}
	p.index = (p.index + delta + len(p.sessions)) % len(p.sessions)
}

// status describes one session's attachment state.
func (p *picker) status(s protocol.SessionSummary) string {
	if s.Controllers > 0 {
		return "attached"
	}
	return "free"
}

// pickerChrome is the number of rows around the session list: title, blank,
// blank before the hint, and the hint.
const pickerChrome = 4

// visibleRows is how many session lines fit on screen.
func (p *picker) visibleRows() int {
	n := p.rows - 1 - pickerChrome
	if n < 1 {
		n = 1
	}
	if n > len(p.sessions) {
		n = len(p.sessions)
	}
	return n
}

// windowStart is the first visible session index, kept around the selection.
func (p *picker) windowStart() int {
	n := p.visibleRows()
	if n == 0 || p.index < n {
		return 0
	}
	start := p.index - n + 1
	if last := len(p.sessions) - n; start > last {
		start = last
	}
	return start
}

// render draws the whole picker screen. The cursor is hidden by the caller's
// alt-screen setup.
func (p *picker) render() []byte {
	var b strings.Builder
	b.WriteString("\x1b[H")
	start := p.windowStart()
	end := start + p.visibleRows()
	title := "term — choose a session"
	if end < len(p.sessions) || start > 0 {
		title = fmt.Sprintf("term — choose a session (%d-%d of %d)", start+1, end, len(p.sessions))
	}
	lines := make([]string, 0, p.visibleRows()+pickerChrome)
	lines = append(lines, title, "")
	for i := start; i < end; i++ {
		s := p.sessions[i]
		marker := "  "
		if i == p.index {
			marker = "▶ "
		}
		name := policy.SanitizeText(s.Name, 128)
		if name == "" {
			name = "-"
		}
		stitle, cwd := "", ""
		if m, ok := p.meta[s.ID]; ok {
			stitle = policy.SanitizeText(m.Title, 200)
			cwd = policy.SanitizeText(m.CWD, 300)
		}
		line := fmt.Sprintf("%s#%-3d %-18s %-24s %-20s %s", marker, s.ID, name, stitle, cwd, p.status(s))
		lines = append(lines, line)
	}
	lines = append(lines, "", "↑/↓ or j/k move · Enter attach · n new session · q quit")
	for y, line := range lines {
		if y >= p.rows-1 {
			break
		}
		if p.cols > 0 {
			line = truncateWidth(line, p.cols)
		}
		b.WriteString(line)
		b.WriteString("\x1b[K\r\n")
	}
	// Clear whatever the previous list left below.
	b.WriteString("\x1b[0J")
	return []byte(b.String())
}

// cellWidth returns how many columns s occupies in a terminal.
func cellWidth(s string) int {
	n := 0
	for _, r := range s {
		n += runeCellWidth(r)
	}
	return n
}

func runeCellWidth(r rune) int {
	switch {
	case r == 0x200d, r == 0xfe0f, unicode.Is(unicode.Mn, r), unicode.Is(unicode.Me, r):
		return 0
	}
	kind := width.LookupRune(r).Kind()
	if kind == width.EastAsianWide || kind == width.EastAsianFullwidth {
		return 2
	}
	return 1
}

// truncateWidth cuts s to at most limit columns, never splitting a wide glyph.
func truncateWidth(s string, limit int) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		w := runeCellWidth(r)
		if n+w > limit {
			break
		}
		b.WriteRune(r)
		n += w
	}
	return b.String()
}

// key applies one input item and reports the action when the picker is done.
func (p *picker) key(it item) (pickAct, protocol.SessionID, bool) {
	switch it.kind {
	case itemEvent:
		switch it.ev.key {
		case keyUp:
			p.move(-1)
		case keyDown:
			p.move(1)
		case keyEnter:
			return pickAttach, p.selected(), true
		case keyEscape:
			return pickQuit, 0, true
		case keyRune, keyNone, keyTab, keyBackspace, keyDelete, keyInsert,
			keyHome, keyEnd, keyPageUp, keyPageDown, keyLeft, keyRight,
			keyF1, keyF2, keyF3, keyF4, keyF5, keyF6, keyF7, keyF8, keyF9,
			keyF10, keyF11, keyF12:
		}
		if it.ev.mods == modCtrl && it.ev.key == keyRune && it.ev.rune == 'q' {
			return pickQuit, 0, true
		}
	case itemText:
		switch strings.TrimSpace(string(it.text)) {
		case "k":
			p.move(-1)
		case "j":
			p.move(1)
		case "n", "N":
			return pickNew, 0, true
		case "q", "Q":
			return pickQuit, 0, true
		}
	case itemPaste:
	}
	return 0, 0, false
}

// errPickerQuit reports that the user left the picker without attaching.
var errPickerQuit = errors.New("picker quit")

// runPicker shows the chooser until the user picks, asks for a new session or
// quits. The alternate screen must already be active.
func runPicker(p *picker, out *os.File, items <-chan []item, quit <-chan error, winch <-chan os.Signal, interrupt <-chan os.Signal) (protocol.SessionID, error) {
	draw := func() { _, _ = out.Write(p.render()) }
	draw()
	for {
		select {
		case <-interrupt:
			return 0, errPickerQuit
		case batch := <-items:
			for _, it := range batch {
				act, sid, done := p.key(it)
				if !done {
					draw()
					continue
				}
				switch act {
				case pickAttach:
					return sid, nil
				case pickNew:
					return 0, nil
				case pickQuit:
					return 0, errPickerQuit
				}
			}
		case <-winch:
			cols, rows := termSize(out)
			p.cols, p.rows = cols, rows
			draw()
		case err := <-quit:
			return 0, err
		}
	}
}
