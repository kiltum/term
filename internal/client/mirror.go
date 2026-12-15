// Package client contains the UI-side view of a core session. A Mirror is a
// mutable copy of one pane's terminal state: it implements the renderer,
// selection and search source contracts without owning a PTY or a vt.Screen.
package client

import (
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/search"
	"github.com/kiltum/term/internal/selection"
	"github.com/kiltum/term/vt"
)

// ColorOverrides holds the application-set colors for one pane. The Has flags
// distinguish an explicit OSC color from "inherit the client's base theme";
// PaletteSet does the same per palette entry. This is what lets several clients
// render one session with different themes while OSC 4/10/11/12 overrides stay
// shared.
type ColorOverrides struct {
	FG, BG, Cursor          vt.Color
	HasFG, HasBG, HasCursor bool
	Palette                 vt.Palette
	PaletteSet              [256]bool
}

// Colors is a client base theme plus the session's application overrides.
type Colors struct {
	BaseFG, BaseBG, BaseCursor vt.Color
	BasePalette                vt.Palette
	Overrides                  ColorOverrides
}

// DefaultColors returns the effective default foreground, background and
// cursor colors. Application overrides win; unset entries use the client base.
func (c Colors) DefaultColors() (fg, bg, cursor vt.Color) {
	fg, bg, cursor = c.BaseFG, c.BaseBG, c.BaseCursor
	if c.Overrides.HasFG {
		fg = c.Overrides.FG
	}
	if c.Overrides.HasBG {
		bg = c.Overrides.BG
	}
	if c.Overrides.HasCursor {
		cursor = c.Overrides.Cursor
	}
	return fg, bg, cursor
}

// PaletteColor returns the effective palette entry.
func (c Colors) PaletteColor(i uint8) vt.Color {
	if c.Overrides.PaletteSet[i] {
		return c.Overrides.Palette[i]
	}
	return c.BasePalette[i]
}

// CursorState is the application-visible cursor position and any explicit
// DECSCUSR/mode-12 overrides. HasStyle/HasBlink report whether the application
// has set the value; otherwise the client's CursorDefaults apply.
type CursorState struct {
	X, Y     int
	Visible  bool
	Style    vt.CursorStyle
	HasStyle bool
	Blink    bool
	HasBlink bool
}

// CursorDefaults are the client's configured cursor style and blink.
type CursorDefaults struct {
	Style vt.CursorStyle
	Blink bool
}

// Mirror is a client-side copy of one pane. It is not safe for concurrent use;
// the UI event loop owns it.
type Mirror struct {
	cols, rows  int
	scrollback  int
	visible     [][]vt.Cell
	visibleWrap []bool
	scrollTotal uint64
	history     map[int][]vt.Cell
	historyWrap map[int]bool
	text        map[uint32]string
	links       map[uint32]vt.Hyperlink
	textBytes   int
	linkBytes   int

	generation     uint64
	cursor         CursorState
	cursorDefaults CursorDefaults
	modes          vt.Modes
	colors         Colors
	reverse        bool
	title          string
	cwd            string
}

// NewMirror returns an empty pane mirror with the given grid.
func NewMirror(cols, rows int) *Mirror {
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	m := &Mirror{
		cols:        cols,
		rows:        rows,
		visible:     make([][]vt.Cell, rows),
		visibleWrap: make([]bool, rows),
		history:     make(map[int][]vt.Cell),
		historyWrap: make(map[int]bool),
		text:        make(map[uint32]string),
		links:       make(map[uint32]vt.Hyperlink),
	}
	return m
}

// Reset replaces the grid and drops all pane state. It is used for a full
// attach/resync snapshot.
func (m *Mirror) Reset(cols, rows int) {
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	m.cols, m.rows = cols, rows
	m.scrollback = 0
	m.generation = 0
	m.visible = make([][]vt.Cell, rows)
	m.visibleWrap = make([]bool, rows)
	m.history = make(map[int][]vt.Cell)
	m.historyWrap = make(map[int]bool)
	clear(m.text)
	clear(m.links)
	m.textBytes = 0
	m.linkBytes = 0
}

// SetVisible replaces the visible grid and scrollback metadata. Rows may have
// any length; missing rows read as nil/empty. It is a full visible snapshot,
// not a damage update.
func (m *Mirror) SetVisible(scrollback int, rows [][]vt.Cell, wrapped []bool) {
	if scrollback < 0 {
		scrollback = 0
	}
	m.scrollback = scrollback
	for doc := range m.history {
		if doc >= scrollback {
			delete(m.history, doc)
			delete(m.historyWrap, doc)
		}
	}
	if len(rows) != m.rows {
		m.visible = make([][]vt.Cell, m.rows)
		m.visibleWrap = make([]bool, m.rows)
	}
	for y := 0; y < m.rows; y++ {
		var src []vt.Cell
		if y < len(rows) {
			src = rows[y]
		}
		m.visible[y] = append(m.visible[y][:0], src...)
		m.visibleWrap[y] = y < len(wrapped) && wrapped[y]
	}
}

// SetRow replaces one visible row after a damage update.
func (m *Mirror) SetRow(y int, cells []vt.Cell) {
	if y < 0 || y >= m.rows {
		return
	}
	m.visible[y] = append(m.visible[y][:0], cells...)
}

// SetWrapped updates one visible row's soft-wrap flag.
func (m *Mirror) SetWrapped(y int, wrapped bool) {
	if y >= 0 && y < m.rows {
		m.visibleWrap[y] = wrapped
	}
}

// PreserveHistory keeps the scrollback cache valid across a frame whose
// scrollback counters grew. Call it before applying that frame, while the old
// visible grid is still current. Cached pages shift left by the number of
// evicted rows, and the live rows that just moved into scrollback are copied
// into the cache so a scrolled-back repaint does not show blanks.
func (m *Mirror) PreserveHistory(oldTotal, newTotal uint64, newRetained, oldOffset, rows int) {
	if newRetained < 0 {
		return
	}
	if newTotal < oldTotal {
		// The document was cleared or reset; no cached page names these rows.
		clear(m.history)
		clear(m.historyWrap)
		return
	}
	delta := int(newTotal - oldTotal)
	evicted := m.scrollback + delta - newRetained
	if evicted > 0 {
		m.shiftHistory(evicted, newRetained)
	}
	if delta == 0 {
		return
	}
	// Only the live rows that were inside the anchored viewport need to be
	// cached; once the viewport is a full screen above the live grid, new
	// output is below it and can be fetched on demand.
	if oldOffset <= 0 {
		return
	}
	count := min(delta, len(m.visible), rows-oldOffset)
	if count <= 0 || delta > newRetained {
		return
	}
	first := newRetained - delta
	for i := 0; i < count; i++ {
		doc := first + i
		if doc < 0 || doc >= newRetained {
			continue
		}
		m.history[doc] = append([]vt.Cell(nil), m.visible[i]...)
		if i < len(m.visibleWrap) {
			m.historyWrap[doc] = m.visibleWrap[i]
		}
	}
}

func (m *Mirror) shiftHistory(evicted, retained int) {
	history := make(map[int][]vt.Cell, len(m.history))
	wrapped := make(map[int]bool, len(m.historyWrap))
	for doc, cells := range m.history {
		next := doc - evicted
		if next < 0 || next >= retained {
			continue
		}
		history[next] = cells
		wrapped[next] = m.historyWrap[doc]
	}
	m.history = history
	m.historyWrap = wrapped
}

// SetHistory installs a copied scrollback page. first is the absolute document
// row of rows[0]. Pages may arrive in any order.
func (m *Mirror) SetHistory(first int, rows [][]vt.Cell, wrapped []bool) {
	for i, cells := range rows {
		doc := first + i
		if doc < 0 || doc >= m.scrollback {
			continue
		}
		m.history[doc] = append([]vt.Cell(nil), cells...)
		if i < len(wrapped) {
			m.historyWrap[doc] = wrapped[i]
		}
	}
}

// AddClusters merges decoded grapheme-cluster strings into the mirror. The
// table keeps the vt limits: a frame that exceeds them drops the excess instead
// of growing without bound.
func (m *Mirror) AddClusters(clusters map[uint32]string) {
	for id, text := range clusters {
		if id == 0 || text == "" || len(text) > protocol.MaxClusterStringLen {
			continue
		}
		old, exists := m.text[id]
		if !exists && len(m.text) >= protocol.MaxClusters {
			continue
		}
		if m.textBytes-len(old)+len(text) > protocol.MaxClusterTableBytes {
			continue
		}
		m.textBytes += len(text) - len(old)
		m.text[id] = text
	}
}

// AddLinks merges hyperlink table entries into the mirror under the same
// per-table caps as the vt link table.
func (m *Mirror) AddLinks(links map[uint32]vt.Hyperlink) {
	for id, link := range links {
		if id == 0 || len(link.URI) > protocol.MaxLinkURILen || len(link.Params) > protocol.MaxLinkParamsLen {
			continue
		}
		old, exists := m.links[id]
		if !exists && len(m.links) >= protocol.MaxLinks {
			continue
		}
		if m.linkBytes-len(old.URI)-len(old.Params)+len(link.URI)+len(link.Params) > protocol.MaxLinkTableBytes {
			continue
		}
		m.linkBytes += len(link.URI) + len(link.Params) - len(old.URI) - len(old.Params)
		m.links[id] = link
	}
}

// Hyperlink resolves an OSC 8 link id stored on a cell.
func (m *Mirror) Hyperlink(id uint32) (vt.Hyperlink, bool) {
	link, ok := m.links[id]
	return link, ok
}

// SetCursor replaces the application cursor state.
func (m *Mirror) SetCursor(c CursorState) { m.cursor = c }

// SetCursorDefaults sets the client's fallback cursor style and blink.
func (m *Mirror) SetCursorDefaults(d CursorDefaults) { m.cursorDefaults = d }

// SetModes replaces the shared terminal modes. Input encoding reads these.
func (m *Mirror) SetModes(modes vt.Modes) { m.modes = modes }

// Modes returns the last known terminal modes.
func (m *Mirror) Modes() vt.Modes { return m.modes }

// SetColors replaces the client base plus session color overrides.
func (m *Mirror) SetColors(colors Colors) { m.colors = colors }

// SetBaseColors replaces the client base theme while keeping the
// application-set overrides already recorded from the session.
func (m *Mirror) SetBaseColors(colors Colors) {
	colors.Overrides = m.colors.Overrides
	m.colors = colors
}

// Colors returns the current base and overrides.
func (m *Mirror) Colors() Colors { return m.colors }

// SetReverseVideo records DECSCNM.
func (m *Mirror) SetReverseVideo(on bool) { m.reverse = on }

// SetTitle records the application-visible title.
func (m *Mirror) SetTitle(title string) { m.title = title }

// Title returns the application-visible title.
func (m *Mirror) Title() string { return m.title }

// SetCWD records the session working directory reported by the shell.
func (m *Mirror) SetCWD(cwd string) { m.cwd = cwd }

// CWD returns the last reported working directory.
func (m *Mirror) CWD() string { return m.cwd }

// Size implements render.ScreenSource.
func (m *Mirror) Size() (cols, rows int) { return m.cols, m.rows }

// ScrollbackLen implements render.ScreenSource.
func (m *Mirror) ScrollbackLen() int { return m.scrollback }

// ScrollbackTotal returns the cumulative number of pushed lines. Together with
// ScrollbackLen it yields the evicted count image anchors need.
func (m *Mirror) ScrollbackTotal() uint64 { return m.scrollTotal }

// SetScrollbackTotal updates the cumulative push count.
func (m *Mirror) SetScrollbackTotal(n uint64) { m.scrollTotal = n }

// Cursor implements render.ScreenSource.
func (m *Mirror) Cursor() vt.Cursor {
	style := m.cursorDefaults.Style
	if m.cursor.HasStyle {
		style = m.cursor.Style
	}
	blink := m.cursorDefaults.Blink
	if m.cursor.HasBlink {
		blink = m.cursor.Blink
	}
	return vt.Cursor{
		X:       m.cursor.X,
		Y:       m.cursor.Y,
		Visible: m.cursor.Visible,
		Style:   style,
		Blink:   blink,
	}
}

// DefaultColors implements render.ScreenSource.
func (m *Mirror) DefaultColors() (fg, bg, cursor vt.Color) {
	return m.colors.DefaultColors()
}

// ReverseVideo implements render.ScreenSource.
func (m *Mirror) ReverseVideo() bool { return m.reverse }

// PaletteColor implements render.ScreenSource.
func (m *Mirror) PaletteColor(i uint8) vt.Color { return m.colors.PaletteColor(i) }

// ScrollbackRow implements render.ScreenSource. A page that has not been
// fetched reads as nil; the UI requests it from core.
func (m *Mirror) ScrollbackRow(i int) []vt.Cell {
	if i < 0 || i >= m.scrollback {
		return nil
	}
	return m.history[i]
}

// Row implements render.ScreenSource.
func (m *Mirror) Row(y int) []vt.Cell {
	if y < 0 || y >= m.rows {
		return nil
	}
	return m.visible[y]
}

// DocumentRow returns a row in absolute document coordinates. Row 0 is the
// oldest retained scrollback line. Unfetched history reads as nil.
func (m *Mirror) DocumentRow(doc int) []vt.Cell {
	switch {
	case doc < 0:
		return nil
	case doc < m.scrollback:
		return m.history[doc]
	case doc < m.scrollback+m.rows:
		return m.visible[doc-m.scrollback]
	default:
		return nil
	}
}

// Wrapped reports whether doc soft-wraps into the next row.
func (m *Mirror) Wrapped(doc int) bool {
	switch {
	case doc < 0:
		return false
	case doc < m.scrollback:
		return m.historyWrap[doc]
	case doc < m.scrollback+m.rows:
		return m.visibleWrap[doc-m.scrollback]
	default:
		return false
	}
}

// CellText resolves a cell's grapheme cluster. It matches
// vt.RenderSnapshot.CellText.
func (m *Mirror) CellText(c vt.Cell) string {
	if c.Width == 0 || c.Image != 0 {
		return ""
	}
	if c.Cluster != 0 {
		if text := m.text[c.Cluster]; text != "" {
			return text
		}
	}
	if c.Rune == 0 {
		return " "
	}
	return string(c.Rune)
}

// SelectionSource returns the source selection needs for this pane.
func (m *Mirror) SelectionSource(wordChars string) selection.Source {
	return selection.Source{
		Line:      m.DocumentRow,
		CellText:  m.CellText,
		Cols:      m.cols,
		WordChars: wordChars,
	}
}

// SearchSnapshot returns a self-contained source for searching rows
// [0, scrollback+rows) on another goroutine. Visible rows and cluster text are
// copied; cached history rows are immutable after insertion.
func (m *Mirror) SearchSnapshot() search.Source {
	total := m.scrollback + m.rows
	lines := make([][]vt.Cell, total)
	wraps := make([]bool, total)
	for doc := 0; doc < total; doc++ {
		if doc < m.scrollback {
			lines[doc] = m.history[doc]
			wraps[doc] = m.historyWrap[doc]
		} else {
			y := doc - m.scrollback
			lines[doc] = append([]vt.Cell(nil), m.visible[y]...)
			wraps[doc] = m.visibleWrap[y]
		}
	}
	text := make(map[uint32]string, len(m.text))
	for k, v := range m.text {
		text[k] = v
	}
	return search.Source{
		Line: func(row int) []vt.Cell {
			if row < 0 || row >= len(lines) {
				return nil
			}
			return lines[row]
		},
		CellText: func(c vt.Cell) string {
			if c.Width == 0 || c.Image != 0 {
				return ""
			}
			if c.Cluster != 0 {
				if t := text[c.Cluster]; t != "" {
					return t
				}
			}
			if c.Rune == 0 {
				return " "
			}
			return string(c.Rune)
		},
		Wrapped: func(row int) bool {
			if row < 0 || row >= len(wraps) {
				return false
			}
			return wraps[row]
		},
	}
}

// SearchSource returns the source scrollback search needs for this pane.
func (m *Mirror) SearchSource() search.Source {
	return search.Source{
		Line:     m.DocumentRow,
		CellText: m.CellText,
		Wrapped:  m.Wrapped,
	}
}
