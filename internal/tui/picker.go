package tui

import (
	"errors"
	"fmt"
	"os"
	"strings"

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

// render draws the whole picker screen. The cursor is hidden by the caller's
// alt-screen setup.
func (p *picker) render() []byte {
	var b strings.Builder
	b.WriteString("\x1b[H")
	lines := make([]string, 0, len(p.sessions)+4)
	lines = append(lines, "term — choose a session", "")
	for i, s := range p.sessions {
		marker := "  "
		if i == p.index {
			marker = "▶ "
		}
		name := s.Name
		if name == "" {
			name = "-"
		}
		title, cwd := "", ""
		if m, ok := p.meta[s.ID]; ok {
			title, cwd = m.Title, m.CWD
		}
		line := fmt.Sprintf("%s#%-3d %-18s %-24s %-20s %s", marker, s.ID, name, title, cwd, p.status(s))
		lines = append(lines, line)
	}
	lines = append(lines, "", "↑/↓ or j/k move · Enter attach · n new session · q quit")
	for y, line := range lines {
		if y >= p.rows-1 {
			break
		}
		if p.cols > 0 {
			if runes := []rune(line); len(runes) > p.cols {
				line = string(runes[:p.cols])
			}
		}
		b.WriteString(line)
		b.WriteString("\x1b[K\r\n")
	}
	// Clear whatever the previous list left below.
	b.WriteString("\x1b[0J")
	return []byte(b.String())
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
func runPicker(p *picker, out *os.File, items <-chan []item, quit <-chan error, winch <-chan os.Signal) (protocol.SessionID, error) {
	draw := func() { _, _ = out.Write(p.render()) }
	draw()
	for {
		select {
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
