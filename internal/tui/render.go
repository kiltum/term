package tui

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/policy"
	"github.com/kiltum/term/vt"
)

// renderer draws one pane mirror as ANSI and diffs against the previous frame.
type renderer struct {
	prev      [][]vt.Cell
	prevSGR   string
	lastTitle string
	termCols  int
	termRows  int
}

// frame appends the escape sequence that turns the outer terminal into the
// current mirror state. termCols and termRows are the outer terminal's size;
// an observer sees a pane sized by its controller, so the mirror is clipped or
// padded to fit. status, when non-empty, replaces the bottom row.
func (r *renderer) frame(m *client.Mirror, status string, termCols, termRows int) []byte {
	cols, rows := m.Size()
	if cols < 1 || rows < 1 || termCols < 1 || termRows < 1 {
		return nil
	}
	drawCols := min(cols, termCols)
	drawRows := min(rows, termRows)
	var b bytes.Buffer
	// Reset the scroll region and hide the cursor while drawing; the cursor
	// is placed at the end.
	if r.lastTitle != m.Title() {
		r.lastTitle = m.Title()
		title := policy.SanitizeText(m.Title(), 128)
		if title != "" {
			fmt.Fprintf(&b, "\x1b]0;%s\x07", title)
		}
	}
	b.WriteString("\x1b[?25l")

	if r.termCols != termCols || r.termRows != termRows {
		r.prev = make([][]vt.Cell, termRows)
		r.prevSGR = ""
		r.termCols, r.termRows = termCols, termRows
	}
	defaultFG, defaultBG, _ := m.DefaultColors()
	colors := m.Colors()
	reverse := m.ReverseVideo()

	for y := 0; y < termRows; y++ {
		var row []vt.Cell
		if y < drawRows {
			row = m.Row(y)
			if len(row) > drawCols {
				row = row[:drawCols]
			}
		}
		if status != "" && y == termRows-1 {
			row = statusCells(status, termCols)
		}
		if slices.Equal(row, r.prev[y]) {
			continue
		}
		fmt.Fprintf(&b, "\x1b[%d;1H", y+1)
		// Reset the pen before erasing so a colored cell left by the previous
		// frame cannot bleed into the cleared tail. The row is redrawn from
		// column 1 with fresh SGR state.
		b.WriteString("\x1b[0m\x1b[2K")
		r.prevSGR = ""
		if len(row) > 0 {
			renderRow(&b, m, row, drawCols, colors, defaultFG, defaultBG, reverse, &r.prevSGR)
		}
		r.prev[y] = append(r.prev[y][:0], row...)
	}
	b.WriteString("\x1b[0m")
	r.prevSGR = ""

	cur := m.Cursor()
	if status == "" && cur.Visible && cur.Y < drawRows && cur.X < drawCols {
		fmt.Fprintf(&b, "\x1b[%d;%dH", cur.Y+1, cur.X+1)
		b.WriteString(cursorStyle(cur))
		b.WriteString("\x1b[?25h")
	}
	return b.Bytes()
}

// renderRow writes the cells of one row, emitting SGR only when the pen
// changes. Trailing blanks are skipped; the caller erases the line.
func renderRow(b *bytes.Buffer, m *client.Mirror, cells []vt.Cell, cols int, colors client.Colors, defaultFG, defaultBG vt.Color, reverse bool, lastSGR *string) {
	last := -1 // last column that must be drawn
	for i, c := range cells {
		if c.Width != 0 && (c.Rune != ' ' || c.Cluster != 0 || c.Attr != 0 || c.BG.Mode != vt.ColorDefault) {
			last = i
		}
	}
	if last < 0 {
		return
	}
	if last >= cols {
		last = cols - 1
	}
	for i := 0; i <= last && i < len(cells); i++ {
		c := cells[i]
		if c.Width == 0 {
			continue // continuation of a wide cell already printed
		}
		if c.Width == 2 && i+1 >= cols {
			continue // the right half is off-screen; do not wrap the line
		}
		if pen := cellSGR(c, colors, defaultFG, defaultBG, reverse); pen != *lastSGR {
			b.WriteString(pen)
			*lastSGR = pen
		}
		// Cell text is untrusted terminal output and goes straight to the
		// outer terminal: strip bidi controls and C0/C1 so it cannot reorder
		// or inject escape sequences there.
		text := policy.SanitizeText(m.CellText(c), 1024)
		if text == "" {
			text = " "
		}
		b.WriteString(text)
		if c.Width == 2 {
			i++ // the continuation cell advances with the glyph
		}
	}
}

// cellSGR builds the SGR sequence for a cell.
func cellSGR(c vt.Cell, colors client.Colors, defaultFG, defaultBG vt.Color, reverse bool) string {
	fgColor, bgColor := c.FG, c.BG
	rev := (c.Attr&vt.AttrReverse != 0) != reverse
	if rev {
		fgColor, bgColor = bgColor, fgColor
	}
	fg := resolveColor(fgColor, defaultFG, colors, true)
	bg := resolveColor(bgColor, defaultBG, colors, false)
	var parts []string
	// With both sides on the terminal's own defaults, swapping resolves to
	// nothing; SGR 7 is the only way to show inverse video.
	if rev && fg == "" && bg == "" {
		parts = append(parts, "7")
	}
	if c.Attr&vt.AttrBold != 0 {
		parts = append(parts, "1")
	}
	if c.Attr&vt.AttrFaint != 0 {
		parts = append(parts, "2")
	}
	if c.Attr&vt.AttrItalic != 0 {
		parts = append(parts, "3")
	}
	if c.Attr&vt.AttrUnderline != 0 {
		parts = append(parts, "4")
	}
	if c.Attr&vt.AttrBlink != 0 {
		parts = append(parts, "5")
	}
	if c.Attr&vt.AttrConceal != 0 {
		parts = append(parts, "8")
	}
	if c.Attr&vt.AttrStrike != 0 {
		parts = append(parts, "9")
	}
	if c.Attr&vt.AttrOverline != 0 {
		parts = append(parts, "53")
	}
	if fg != "" {
		parts = append(parts, fg)
	}
	if bg != "" {
		parts = append(parts, bg)
	}
	if len(parts) == 0 {
		return "\x1b[0m"
	}
	return "\x1b[0;" + strings.Join(parts, ";") + "m"
}

// resolveColor maps a cell color to SGR parameters. Default colors become the
// application's OSC 10/11 override when it set one; otherwise they stay the
// outer terminal's defaults.
func resolveColor(c, def vt.Color, colors client.Colors, fg bool) string {
	prefix := 38
	if !fg {
		prefix = 48
	}
	code := func(col vt.Color) string {
		switch col.Mode {
		case vt.ColorDefault:
			return ""
		case vt.ColorIndexed:
			if colors.Overrides.PaletteSet[col.Index()] {
				p := colors.Overrides.Palette[col.Index()]
				if p.Mode == vt.ColorRGB {
					return fmt.Sprintf("%d;2;%d;%d;%d", prefix, p.R, p.G, p.B)
				}
			}
			return fmt.Sprintf("%d;5;%d", prefix, col.Index())
		case vt.ColorRGB:
			return fmt.Sprintf("%d;2;%d;%d;%d", prefix, col.R, col.G, col.B)
		default:
			return ""
		}
	}
	if c.Mode == vt.ColorDefault {
		return code(def)
	}
	return code(c)
}

// cursorStyle returns the DECSCUSR sequence for the cursor shape.
func cursorStyle(c vt.Cursor) string {
	style := 0
	switch c.Style {
	case vt.CursorUnderline:
		style = 3
	case vt.CursorBar:
		style = 5
	case vt.CursorBlock:
		style = 1
	default:
		style = 1
	}
	if !c.Blink {
		style++
	}
	return fmt.Sprintf("\x1b[%d q", style)
}

// statusCells builds a one-row reversed line for the paste prompt or the
// read-only banner.
func statusCells(text string, cols int) []vt.Cell {
	runes := []rune(text)
	cells := make([]vt.Cell, cols)
	for i := range cells {
		r := ' '
		if i < len(runes) {
			r = runes[i]
		}
		cells[i] = vt.Cell{Rune: r, Width: 1, Attr: vt.AttrReverse}
	}
	return cells
}
