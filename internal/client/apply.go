package client

import (
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/vt"
)

// ApplyFull replaces the mirror from a full pane snapshot. The client base
// theme is preserved; only application-set overrides are taken from the
// snapshot.
func (m *Mirror) ApplyFull(s protocol.PaneSnapshot) {
	m.Reset(int(s.State.Cols), int(s.State.Rows))
	m.generation = s.Generation
	rows := make([][]vt.Cell, len(s.Rows))
	wrapped := make([]bool, len(s.Rows))
	for i, row := range s.Rows {
		rows[i] = row.Cells
		wrapped[i] = row.Wrapped
	}
	m.SetVisible(int(s.State.Scrollback), rows, wrapped)
	m.AddClusters(s.Clusters)
	m.AddLinks(s.Links)
	m.applyState(s.State)
}

// ApplyDamage applies a damaged-row frame when its generation matches the
// current full snapshot. It returns false for a stale generation.
func (m *Mirror) ApplyDamage(d protocol.PaneDamage) bool {
	if d.Generation != 0 && m.generation != 0 && d.Generation != m.generation {
		return false
	}
	m.applyState(d.State)
	for _, row := range d.Rows {
		m.SetRow(int(row.Index), row.Cells)
		m.SetWrapped(int(row.Index), row.Wrapped)
	}
	m.AddClusters(d.Clusters)
	m.AddLinks(d.Links)
	return true
}

// ApplyState applies state-only changes (cursor, modes, title, colors) without
// touching rows.
func (m *Mirror) ApplyState(s protocol.PaneState) { m.applyState(s) }

func (m *Mirror) applyState(s protocol.PaneState) {
	m.SetScrollback(int(s.Scrollback))
	m.SetScrollbackTotal(s.ScrollbackTotal)
	m.SetModes(s.Modes)
	m.SetReverseVideo(s.Reverse)
	m.SetTitle(s.Title)
	m.SetCWD(s.CWD)
	m.SetOverrides(s.Colors)
	style := s.Cursor.Style
	if s.CursorOverrides.HasStyle {
		style = s.CursorOverrides.Style
	}
	blink := s.Cursor.Blink
	if s.CursorOverrides.HasBlink {
		blink = s.CursorOverrides.Blink
	}
	m.SetCursor(CursorState{
		X:        s.Cursor.X,
		Y:        s.Cursor.Y,
		Visible:  s.Cursor.Visible,
		Style:    style,
		HasStyle: s.CursorOverrides.HasStyle,
		Blink:    blink,
		HasBlink: s.CursorOverrides.HasBlink,
	})
}

// SetOverrides replaces the application-set color state from a session while
// keeping the client base theme.
func (m *Mirror) SetOverrides(o vt.ColorOverrides) {
	m.colors.Overrides = ColorOverrides{
		FG:         o.FG,
		BG:         o.BG,
		Cursor:     o.Cursor,
		HasFG:      o.HasFG,
		HasBG:      o.HasBG,
		HasCursor:  o.HasCursor,
		Palette:    o.Palette,
		PaletteSet: o.PaletteSet,
	}
}

// SetScrollback updates retained-row metadata without replacing visible rows.
// Cached pages outside the new limit are dropped so the mirror cannot retain
// more history documents than the scrollback allows.
func (m *Mirror) SetScrollback(n int) {
	if n < 0 {
		n = 0
	}
	m.scrollback = n
	for doc := range m.history {
		if doc >= n {
			delete(m.history, doc)
			delete(m.historyWrap, doc)
		}
	}
}

// ApplyHistory installs a scrollback page.
func (m *Mirror) ApplyHistory(h protocol.PaneHistory) {
	rows := make([][]vt.Cell, len(h.Rows))
	wrapped := make([]bool, len(h.Rows))
	for i, row := range h.Rows {
		rows[i] = row.Cells
		wrapped[i] = row.Wrapped
	}
	m.SetHistory(int(h.FirstDocRow), rows, wrapped)
	m.AddClusters(h.Clusters)
	m.AddLinks(h.Links)
}

// Generation returns the generation of the last full snapshot.
func (m *Mirror) Generation() uint64 { return m.generation }
