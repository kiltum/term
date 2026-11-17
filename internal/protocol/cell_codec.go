package protocol

import (
	"fmt"
	"sort"
	"unicode/utf8"

	"github.com/kiltum/term/vt"
)

// maxKittyKeyboardFlags bounds the kitty keyboard flag word accepted on the
// wire. The current protocol defines five flags; sixteen bits leave room for
// additive flags without ever narrowing int on a 32-bit build.
const maxKittyKeyboardFlags = 0xffff

// modesBoolMask covers the bitmap of vt.Modes boolean fields. Bits above it are
// reserved and rejected, so a future mode cannot be silently dropped by an old
// decoder.
const modesBoolMask uint32 = 1<<20 - 1

// CellRow is one encoded terminal row. Index is the visible row index for
// snapshot and damage frames, and the zero-based position inside the page for
// history frames. Wrapped is the line's soft-wrap flag.
type CellRow struct {
	// Index is the row number within the frame.
	Index uint16
	// Wrapped reports whether the row soft-wrapped into the next one.
	Wrapped bool
	// Cells is the row's cells, in column order.
	Cells []vt.Cell
}

// PaneState is the presentation-neutral state of one pane: geometry, cursor,
// modes, application color overrides, title and working directory. It carries no
// font, glyph, pixel or renderer data.
type PaneState struct {
	// Cols and Rows are the terminal grid dimensions.
	Cols, Rows uint16
	// Scrollback is the number of retained scrollback lines.
	Scrollback uint32
	// ScrollbackTotal is the cumulative number of lines pushed into the
	// scrollback ring. The difference from Scrollback is the evicted count,
	// which maps monotonic image rows to retained document rows.
	ScrollbackTotal uint64
	// CellPx is the controller's cell size in device pixels.
	CellPx CellSize
	// Cursor is the cursor position and style.
	Cursor vt.Cursor
	// CursorOverrides is the application-set cursor style and blink state.
	CursorOverrides vt.CursorOverrides
	// Modes is the terminal mode state.
	Modes vt.Modes
	// Colors is the application-set default colors and palette entries. Unset
	// entries are marked by the Has flags and PaletteSet, never filled with a
	// core theme.
	Colors vt.ColorOverrides
	// Reverse is DECSCNM, mirroring the worker's explicit frame field.
	Reverse bool
	// Title is the window title.
	Title string
	// CWD is the working directory reported by OSC 7, or empty when unset.
	CWD string
}

// PaneSnapshot is a complete visible pane snapshot. Rows must contain every
// visible row in order; a partial snapshot is not a valid full frame.
type PaneSnapshot struct {
	// Generation increments on a full snapshot or size change.
	Generation uint64
	// FirstDocRow is the absolute document row of visible row 0.
	FirstDocRow uint64
	// State is the pane state at snapshot time.
	State PaneState
	// Clusters holds the text for every non-zero cluster id in Rows.
	Clusters map[uint32]string
	// Links holds every non-zero link id in Rows.
	Links map[uint32]vt.Hyperlink
	// Rows holds every visible row, ordered by Index from 0 to State.Rows-1.
	Rows []CellRow
}

// PaneDamage is a damaged-row frame: current state plus only the changed
// visible rows, their clusters and links.
type PaneDamage struct {
	// Generation is the snapshot generation the damage applies to.
	Generation uint64
	// State is the current pane state.
	State PaneState
	// Clusters holds the text for every non-zero cluster id in Rows.
	Clusters map[uint32]string
	// Links holds every non-zero link id in Rows.
	Links map[uint32]vt.Hyperlink
	// Rows holds the damaged visible rows. Indices must be in range and
	// unique.
	Rows []CellRow
}

// PaneHistory is one page of scrollback rows.
type PaneHistory struct {
	// FirstDocRow is the absolute document row of Rows[0].
	FirstDocRow uint64
	// Clusters holds the text for every non-zero cluster id in Rows.
	Clusters map[uint32]string
	// Links holds every non-zero link id in Rows.
	Links map[uint32]vt.Hyperlink
	// Rows holds the page in order; Index is the zero-based page position.
	Rows []CellRow
}

// color appends one tagged color: a mode byte plus the fields that mode uses.
func (e *encBuf) color(c vt.Color) error {
	switch c.Mode {
	case vt.ColorDefault:
		e.u8(0)
	case vt.ColorIndexed:
		e.u8(1)
		e.u8(c.R)
	case vt.ColorRGB:
		e.u8(2)
		e.u8(c.R)
		e.u8(c.G)
		e.u8(c.B)
	default:
		return fmt.Errorf("%w: color mode %d", ErrInvalidPayload, c.Mode)
	}
	return nil
}

// color reads one tagged color.
func (d *decBuf) color() vt.Color {
	switch d.u8() {
	case 0:
		return vt.DefaultColor()
	case 1:
		return vt.IndexedColor(d.u8())
	case 2:
		return vt.RGBColor(d.u8(), d.u8(), d.u8())
	default:
		d.fail(fmt.Errorf("%w: color mode", ErrInvalidPayload))
		return vt.Color{}
	}
}

// terminalCell appends one terminal cell. It is named separately from the
// CellSize helper in handshake.go.
func (e *encBuf) terminalCell(c vt.Cell) error {
	if c.Rune < 0 || c.Rune > utf8.MaxRune {
		return fmt.Errorf("%w: cell rune %d", ErrInvalidPayload, c.Rune)
	}
	if c.Width > 2 {
		return fmt.Errorf("%w: cell width %d", ErrInvalidPayload, c.Width)
	}
	if c.Underline > vt.UnderlineDashed {
		return fmt.Errorf("%w: underline style %d", ErrInvalidPayload, c.Underline)
	}
	e.u32(uint32(c.Rune))
	e.u8(c.Width)
	e.u16(uint16(c.Attr))
	e.u8(uint8(c.Underline))
	if err := e.color(c.FG); err != nil {
		return err
	}
	if err := e.color(c.BG); err != nil {
		return err
	}
	if err := e.color(c.UL); err != nil {
		return err
	}
	e.u32(c.Cluster)
	e.u32(c.Link)
	e.u32(c.Image)
	e.u32(c.Placement)
	e.u16(c.ImageRow)
	e.u16(c.ImageCol)
	return nil
}

// readTerminalCell reads one terminal cell.
func (d *decBuf) readTerminalCell() vt.Cell {
	var c vt.Cell
	r := d.u32()
	width := d.u8()
	attr := d.u16()
	underline := d.u8()
	c.FG = d.color()
	c.BG = d.color()
	c.UL = d.color()
	c.Cluster = d.u32()
	c.Link = d.u32()
	c.Image = d.u32()
	c.Placement = d.u32()
	c.ImageRow = d.u16()
	c.ImageCol = d.u16()
	if d.err != nil {
		return vt.Cell{}
	}
	if r > utf8.MaxRune {
		d.fail(fmt.Errorf("%w: cell rune %d", ErrInvalidPayload, r))
		return vt.Cell{}
	}
	if width > 2 {
		d.fail(fmt.Errorf("%w: cell width %d", ErrInvalidPayload, width))
		return vt.Cell{}
	}
	if vt.UnderlineStyle(underline) > vt.UnderlineDashed {
		d.fail(fmt.Errorf("%w: underline style %d", ErrInvalidPayload, underline))
		return vt.Cell{}
	}
	c.Rune = rune(r)
	c.Width = width
	c.Attr = vt.Attr(attr)
	c.Underline = vt.UnderlineStyle(underline)
	return c
}

// cellRow appends one row: index, wrapped flag, cell count and cells.
func (e *encBuf) cellRow(row CellRow) error {
	if len(row.Cells) > MaxColumnsPerRow {
		return fmt.Errorf("%w: row cell count %d exceeds %d", ErrInvalidPayload, len(row.Cells), MaxColumnsPerRow)
	}
	e.u16(row.Index)
	e.boolean(row.Wrapped)
	e.u16(uint16(len(row.Cells)))
	for i := range row.Cells {
		if err := e.terminalCell(row.Cells[i]); err != nil {
			return err
		}
	}
	return nil
}

// cellRow reads one row. The declared cell count is bounded by the columns cap
// and by the bytes that remain, so a small payload cannot request a large
// allocation.
func (d *decBuf) cellRow() CellRow {
	var row CellRow
	row.Index = d.u16()
	row.Wrapped = d.boolean()
	count := int(d.u16())
	if d.err != nil {
		return CellRow{}
	}
	if count > MaxColumnsPerRow {
		d.fail(fmt.Errorf("%w: row cell count %d exceeds %d", ErrInvalidPayload, count, MaxColumnsPerRow))
		return CellRow{}
	}
	if count > (len(d.b)-d.off)/minCellBytes {
		d.fail(fmt.Errorf("%w: row cell count %d exceeds remaining bytes", ErrInvalidPayload, count))
		return CellRow{}
	}
	row.Cells = make([]vt.Cell, count)
	for i := range row.Cells {
		row.Cells[i] = d.readTerminalCell()
		if d.err != nil {
			return CellRow{}
		}
	}
	return row
}

// clusters appends a bounded cluster table in id order.
func (e *encBuf) clusters(m map[uint32]string) error {
	if len(m) > MaxClusters {
		return fmt.Errorf("%w: cluster count %d exceeds %d", ErrInvalidPayload, len(m), MaxClusters)
	}
	ids := make([]uint32, 0, len(m))
	total := 0
	for id, text := range m {
		if id == 0 {
			return fmt.Errorf("%w: zero cluster id", ErrInvalidPayload)
		}
		total += len(text)
		ids = append(ids, id)
	}
	if total > MaxClusterTableBytes {
		return fmt.Errorf("%w: cluster table %d bytes exceeds %d", ErrInvalidPayload, total, MaxClusterTableBytes)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	e.u16(uint16(len(ids)))
	for _, id := range ids {
		e.u32(id)
		if err := e.strLimit(m[id], MaxClusterStringLen); err != nil {
			return err
		}
	}
	return nil
}

// clusters reads a bounded cluster table.
func (d *decBuf) clusters() map[uint32]string {
	count := int(d.u16())
	if d.err != nil {
		return nil
	}
	if count > MaxClusters {
		d.fail(fmt.Errorf("%w: cluster count %d exceeds %d", ErrInvalidPayload, count, MaxClusters))
		return nil
	}
	// Each entry has a four-byte id and a four-byte string length at minimum.
	if count > (len(d.b)-d.off)/8 {
		d.fail(fmt.Errorf("%w: cluster count %d exceeds remaining bytes", ErrInvalidPayload, count))
		return nil
	}
	if count == 0 {
		return nil
	}
	m := make(map[uint32]string, count)
	total := 0
	for i := 0; i < count; i++ {
		id := d.u32()
		text := d.str(MaxClusterStringLen)
		if d.err != nil {
			return nil
		}
		if id == 0 {
			d.fail(fmt.Errorf("%w: zero cluster id", ErrInvalidPayload))
			return nil
		}
		if _, ok := m[id]; ok {
			d.fail(fmt.Errorf("%w: duplicate cluster id %d", ErrInvalidPayload, id))
			return nil
		}
		total += len(text)
		if total > MaxClusterTableBytes {
			d.fail(fmt.Errorf("%w: cluster table %d bytes exceeds %d", ErrInvalidPayload, total, MaxClusterTableBytes))
			return nil
		}
		m[id] = text
	}
	return m
}

// links appends a bounded hyperlink table in id order.
func (e *encBuf) links(m map[uint32]vt.Hyperlink) error {
	if len(m) > MaxLinks {
		return fmt.Errorf("%w: link count %d exceeds %d", ErrInvalidPayload, len(m), MaxLinks)
	}
	ids := make([]uint32, 0, len(m))
	total := 0
	for id, link := range m {
		if id == 0 {
			return fmt.Errorf("%w: zero link id", ErrInvalidPayload)
		}
		total += len(link.URI) + len(link.Params)
		ids = append(ids, id)
	}
	if total > MaxLinkTableBytes {
		return fmt.Errorf("%w: link table %d bytes exceeds %d", ErrInvalidPayload, total, MaxLinkTableBytes)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	e.u16(uint16(len(ids)))
	for _, id := range ids {
		link := m[id]
		e.u32(id)
		if err := e.strLimit(link.Params, MaxLinkParamsLen); err != nil {
			return err
		}
		if err := e.strLimit(link.URI, MaxLinkURILen); err != nil {
			return err
		}
	}
	return nil
}

// links reads a bounded hyperlink table.
func (d *decBuf) links() map[uint32]vt.Hyperlink {
	count := int(d.u16())
	if d.err != nil {
		return nil
	}
	if count > MaxLinks {
		d.fail(fmt.Errorf("%w: link count %d exceeds %d", ErrInvalidPayload, count, MaxLinks))
		return nil
	}
	// Each entry has an id and two four-byte string lengths at minimum.
	if count > (len(d.b)-d.off)/12 {
		d.fail(fmt.Errorf("%w: link count %d exceeds remaining bytes", ErrInvalidPayload, count))
		return nil
	}
	if count == 0 {
		return nil
	}
	m := make(map[uint32]vt.Hyperlink, count)
	total := 0
	for i := 0; i < count; i++ {
		id := d.u32()
		params := d.str(MaxLinkParamsLen)
		uri := d.str(MaxLinkURILen)
		if d.err != nil {
			return nil
		}
		if id == 0 {
			d.fail(fmt.Errorf("%w: zero link id", ErrInvalidPayload))
			return nil
		}
		if _, ok := m[id]; ok {
			d.fail(fmt.Errorf("%w: duplicate link id %d", ErrInvalidPayload, id))
			return nil
		}
		total += len(uri) + len(params)
		if total > MaxLinkTableBytes {
			d.fail(fmt.Errorf("%w: link table %d bytes exceeds %d", ErrInvalidPayload, total, MaxLinkTableBytes))
			return nil
		}
		m[id] = vt.Hyperlink{Params: params, URI: uri}
	}
	return m
}

// modes appends a bounded mode state: a boolean bitmap, mouse mode/encoding,
// modifyOtherKeys level and kitty keyboard flags.
func (e *encBuf) modes(m vt.Modes) error {
	if m.MouseMode > vt.MouseAnyEvent {
		return fmt.Errorf("%w: mouse mode %d", ErrInvalidPayload, m.MouseMode)
	}
	if m.MouseEncoding > vt.MouseEncodingSGRPixels {
		return fmt.Errorf("%w: mouse encoding %d", ErrInvalidPayload, m.MouseEncoding)
	}
	if m.ModifyOtherKeys < 0 || m.ModifyOtherKeys > 0xff {
		return fmt.Errorf("%w: modifyOtherKeys %d", ErrInvalidPayload, m.ModifyOtherKeys)
	}
	if m.KittyKeyboardFlags < 0 || m.KittyKeyboardFlags > maxKittyKeyboardFlags {
		return fmt.Errorf("%w: kitty keyboard flags %d", ErrInvalidPayload, m.KittyKeyboardFlags)
	}

	var bits uint32
	set := func(bit uint, v bool) {
		if v {
			bits |= 1 << bit
		}
	}
	set(0, m.ApplicationCursor)
	set(1, m.ApplicationKeypad)
	set(2, m.ReverseVideo)
	set(3, m.Origin)
	set(4, m.AutoWrap)
	set(5, m.Autorepeat)
	set(6, m.CursorVisible)
	set(7, m.CursorBlink)
	set(8, m.Insert)
	set(9, m.NewLineMode)
	set(10, m.AlternateScreen)
	set(11, m.BracketedPaste)
	set(12, m.FocusEvents)
	set(13, m.SynchronizedOutput)
	set(14, m.GraphemeClustering)
	set(15, m.LeftRightMargin)
	set(16, m.MetaSendsEscape)
	set(17, m.AltSendsEscape)
	set(18, m.ReverseWrap)
	set(19, m.MoreFix)

	e.u32(bits)
	e.u8(uint8(m.MouseMode))
	e.u8(uint8(m.MouseEncoding))
	e.u8(uint8(m.ModifyOtherKeys))
	e.u32(uint32(m.KittyKeyboardFlags))
	return nil
}

// modes reads a bounded mode state.
func (d *decBuf) modes() vt.Modes {
	bits := d.u32()
	mouseMode := d.u8()
	mouseEncoding := d.u8()
	modifyOtherKeys := d.u8()
	kittyFlags := d.u32()
	if d.err != nil {
		return vt.Modes{}
	}
	if bits&^modesBoolMask != 0 {
		d.fail(fmt.Errorf("%w: mode bitmap %#x", ErrInvalidPayload, bits))
		return vt.Modes{}
	}
	if vt.MouseMode(mouseMode) > vt.MouseAnyEvent {
		d.fail(fmt.Errorf("%w: mouse mode %d", ErrInvalidPayload, mouseMode))
		return vt.Modes{}
	}
	if vt.MouseEncoding(mouseEncoding) > vt.MouseEncodingSGRPixels {
		d.fail(fmt.Errorf("%w: mouse encoding %d", ErrInvalidPayload, mouseEncoding))
		return vt.Modes{}
	}
	if kittyFlags > maxKittyKeyboardFlags {
		d.fail(fmt.Errorf("%w: kitty keyboard flags %d", ErrInvalidPayload, kittyFlags))
		return vt.Modes{}
	}

	get := func(bit uint) bool { return bits&(1<<bit) != 0 }
	return vt.Modes{
		ApplicationCursor:  get(0),
		ApplicationKeypad:  get(1),
		ReverseVideo:       get(2),
		Origin:             get(3),
		AutoWrap:           get(4),
		Autorepeat:         get(5),
		CursorVisible:      get(6),
		CursorBlink:        get(7),
		Insert:             get(8),
		NewLineMode:        get(9),
		AlternateScreen:    get(10),
		BracketedPaste:     get(11),
		FocusEvents:        get(12),
		SynchronizedOutput: get(13),
		GraphemeClustering: get(14),
		LeftRightMargin:    get(15),
		MetaSendsEscape:    get(16),
		AltSendsEscape:     get(17),
		ReverseWrap:        get(18),
		MoreFix:            get(19),
		MouseMode:          vt.MouseMode(mouseMode),
		MouseEncoding:      vt.MouseEncoding(mouseEncoding),
		ModifyOtherKeys:    int(modifyOtherKeys),
		KittyKeyboardFlags: int(kittyFlags),
	}
}

// cursorOverrides appends application-set cursor style and blink. A field is
// written only when its set flag is true, so an unset field carries no core
// default value on the wire.
func (e *encBuf) cursorOverrides(o vt.CursorOverrides) error {
	if o.Style > vt.CursorBar {
		return fmt.Errorf("%w: cursor style %d", ErrInvalidPayload, o.Style)
	}
	var flags uint8
	if o.HasStyle {
		flags |= 1
	}
	if o.HasBlink {
		flags |= 2
	}
	e.u8(flags)
	if o.HasStyle {
		e.u8(uint8(o.Style))
	}
	if o.HasBlink {
		e.boolean(o.Blink)
	}
	return nil
}

// cursorOverrides reads application-set cursor style and blink. Unset fields
// decode to their zero values, marked by the Has flags.
func (d *decBuf) cursorOverrides() vt.CursorOverrides {
	flags := d.u8()
	if d.err != nil {
		return vt.CursorOverrides{}
	}
	if flags&^uint8(3) != 0 {
		d.fail(fmt.Errorf("%w: cursor override flags %#x", ErrInvalidPayload, flags))
		return vt.CursorOverrides{}
	}
	var o vt.CursorOverrides
	if flags&1 != 0 {
		style := d.u8()
		if d.err != nil {
			return vt.CursorOverrides{}
		}
		if vt.CursorStyle(style) > vt.CursorBar {
			d.fail(fmt.Errorf("%w: cursor style %d", ErrInvalidPayload, style))
			return vt.CursorOverrides{}
		}
		o.Style = vt.CursorStyle(style)
		o.HasStyle = true
	}
	if flags&2 != 0 {
		o.Blink = d.boolean()
		o.HasBlink = true
	}
	if d.err != nil {
		return vt.CursorOverrides{}
	}
	return o
}

// colorOverrides appends the application-set default colors and palette. A
// default color is written only when its set flag is true, and a palette entry
// only when its PaletteSet flag is set, so an unset entry is represented by
// absence rather than by a core theme color.
func (e *encBuf) colorOverrides(c vt.ColorOverrides) error {
	var flags uint8
	if c.HasFG {
		flags |= 1
	}
	if c.HasBG {
		flags |= 2
	}
	if c.HasCursor {
		flags |= 4
	}
	e.u8(flags)
	if c.HasFG {
		if err := e.color(c.FG); err != nil {
			return err
		}
	}
	if c.HasBG {
		if err := e.color(c.BG); err != nil {
			return err
		}
	}
	if c.HasCursor {
		if err := e.color(c.Cursor); err != nil {
			return err
		}
	}

	indices := make([]int, 0, len(c.PaletteSet))
	for i, set := range c.PaletteSet {
		if !set {
			continue
		}
		if c.Palette[i].Mode != vt.ColorRGB {
			return fmt.Errorf("%w: palette entry %d is not RGB", ErrInvalidPayload, i)
		}
		indices = append(indices, i)
	}
	e.u16(uint16(len(indices)))
	for _, i := range indices {
		color := c.Palette[i]
		e.u8(uint8(i))
		e.rgb(RGB{R: color.R, G: color.G, B: color.B})
	}
	return nil
}

// colorOverrides reads the application-set default colors and palette. Unset
// defaults decode to the zero color, marked by the Has flags.
func (d *decBuf) colorOverrides() vt.ColorOverrides {
	var out vt.ColorOverrides
	flags := d.u8()
	if d.err != nil {
		return vt.ColorOverrides{}
	}
	if flags&^uint8(7) != 0 {
		d.fail(fmt.Errorf("%w: color override flags %#x", ErrInvalidPayload, flags))
		return vt.ColorOverrides{}
	}
	out.HasFG = flags&1 != 0
	out.HasBG = flags&2 != 0
	out.HasCursor = flags&4 != 0
	if out.HasFG {
		out.FG = d.color()
	}
	if out.HasBG {
		out.BG = d.color()
	}
	if out.HasCursor {
		out.Cursor = d.color()
	}
	count := int(d.u16())
	if d.err != nil {
		return vt.ColorOverrides{}
	}
	if count > len(out.PaletteSet) {
		d.fail(fmt.Errorf("%w: palette count %d exceeds %d", ErrInvalidPayload, count, len(out.PaletteSet)))
		return vt.ColorOverrides{}
	}
	// Each entry carries a one-byte index and three color bytes.
	if count > (len(d.b)-d.off)/4 {
		d.fail(fmt.Errorf("%w: palette count %d exceeds remaining bytes", ErrInvalidPayload, count))
		return vt.ColorOverrides{}
	}
	for i := 0; i < count; i++ {
		index := d.u8()
		color := d.rgb()
		if d.err != nil {
			return vt.ColorOverrides{}
		}
		if out.PaletteSet[index] {
			d.fail(fmt.Errorf("%w: duplicate palette index %d", ErrInvalidPayload, index))
			return vt.ColorOverrides{}
		}
		out.PaletteSet[index] = true
		out.Palette[index] = vt.RGBColor(color.R, color.G, color.B)
	}
	if d.err != nil {
		return vt.ColorOverrides{}
	}
	return out
}

// paneState appends a pane state block.
func (e *encBuf) paneState(s *PaneState) error {
	if s.Cols < 1 || s.Cols > MaxGridCols {
		return fmt.Errorf("%w: grid cols %d", ErrInvalidPayload, s.Cols)
	}
	if s.Rows < 1 || s.Rows > MaxGridRows {
		return fmt.Errorf("%w: grid rows %d", ErrInvalidPayload, s.Rows)
	}
	if s.Scrollback > MaxScrollback {
		return fmt.Errorf("%w: scrollback %d exceeds %d", ErrInvalidPayload, s.Scrollback, MaxScrollback)
	}
	if s.Cursor.X < 0 || s.Cursor.X > 0xffff || s.Cursor.Y < 0 || s.Cursor.Y > 0xffff {
		return fmt.Errorf("%w: cursor position %d,%d", ErrInvalidPayload, s.Cursor.X, s.Cursor.Y)
	}
	if s.Cursor.Style > vt.CursorBar {
		return fmt.Errorf("%w: cursor style %d", ErrInvalidPayload, s.Cursor.Style)
	}

	e.u16(s.Cols)
	e.u16(s.Rows)
	e.u32(s.Scrollback)
	e.u64(s.ScrollbackTotal)
	e.cell(s.CellPx)
	e.u16(uint16(s.Cursor.X))
	e.u16(uint16(s.Cursor.Y))
	e.boolean(s.Cursor.Visible)
	e.u8(uint8(s.Cursor.Style))
	e.boolean(s.Cursor.Blink)
	if err := e.cursorOverrides(s.CursorOverrides); err != nil {
		return err
	}
	if err := e.modes(s.Modes); err != nil {
		return err
	}
	if err := e.colorOverrides(s.Colors); err != nil {
		return err
	}
	e.boolean(s.Reverse)
	if err := e.strLimit(s.Title, MaxTitleLen); err != nil {
		return err
	}
	if s.CWD == "" {
		e.u8(0)
		return nil
	}
	e.u8(1)
	return e.strLimit(s.CWD, MaxPathLen)
}

// paneState reads a pane state block.
func (d *decBuf) paneState() PaneState {
	var s PaneState
	s.Cols = d.u16()
	s.Rows = d.u16()
	s.Scrollback = d.u32()
	s.ScrollbackTotal = d.u64()
	s.CellPx = d.cell()
	x := d.u16()
	y := d.u16()
	visible := d.boolean()
	style := d.u8()
	blink := d.boolean()
	if d.err != nil {
		return PaneState{}
	}
	if s.Cols < 1 || s.Cols > MaxGridCols {
		d.fail(fmt.Errorf("%w: grid cols %d", ErrInvalidPayload, s.Cols))
		return PaneState{}
	}
	if s.Rows < 1 || s.Rows > MaxGridRows {
		d.fail(fmt.Errorf("%w: grid rows %d", ErrInvalidPayload, s.Rows))
		return PaneState{}
	}
	if s.Scrollback > MaxScrollback {
		d.fail(fmt.Errorf("%w: scrollback %d exceeds %d", ErrInvalidPayload, s.Scrollback, MaxScrollback))
		return PaneState{}
	}
	if vt.CursorStyle(style) > vt.CursorBar {
		d.fail(fmt.Errorf("%w: cursor style %d", ErrInvalidPayload, style))
		return PaneState{}
	}
	s.Cursor = vt.Cursor{
		X:       int(x),
		Y:       int(y),
		Visible: visible,
		Style:   vt.CursorStyle(style),
		Blink:   blink,
	}
	s.CursorOverrides = d.cursorOverrides()
	s.Modes = d.modes()
	s.Colors = d.colorOverrides()
	s.Reverse = d.boolean()
	s.Title = d.str(MaxTitleLen)
	if d.boolean() {
		s.CWD = d.str(MaxPathLen)
	}
	if d.err != nil {
		return PaneState{}
	}
	return s
}

// validateCells rejects a row that references a cluster or link id absent from
// the frame's tables. Worker frames include every referenced entry, so a
// dangling id means a truncated or hand-built frame.
func (d *decBuf) validateCells(rows []CellRow, clusters map[uint32]string, links map[uint32]vt.Hyperlink) {
	for _, row := range rows {
		for _, c := range row.Cells {
			if c.Cluster != 0 {
				if _, ok := clusters[c.Cluster]; !ok {
					d.fail(fmt.Errorf("%w: cell references missing cluster %d", ErrInvalidPayload, c.Cluster))
					return
				}
			}
			if c.Link != 0 {
				if _, ok := links[c.Link]; !ok {
					d.fail(fmt.Errorf("%w: cell references missing link %d", ErrInvalidPayload, c.Link))
					return
				}
			}
		}
	}
}

// paneSnapshot appends a full snapshot. Rows must be complete and ordered.
func (e *encBuf) paneSnapshot(s *PaneSnapshot) error {
	if len(s.Rows) != int(s.State.Rows) {
		return fmt.Errorf("%w: full snapshot has %d rows, grid has %d", ErrInvalidPayload, len(s.Rows), s.State.Rows)
	}
	for i := range s.Rows {
		if s.Rows[i].Index != uint16(i) {
			return fmt.Errorf("%w: full snapshot row %d has index %d", ErrInvalidPayload, i, s.Rows[i].Index)
		}
	}
	e.u64(s.Generation)
	e.u64(s.FirstDocRow)
	if err := e.paneState(&s.State); err != nil {
		return err
	}
	if err := e.clusters(s.Clusters); err != nil {
		return err
	}
	if err := e.links(s.Links); err != nil {
		return err
	}
	e.u16(uint16(len(s.Rows)))
	for i := range s.Rows {
		if err := e.cellRow(s.Rows[i]); err != nil {
			return err
		}
	}
	return nil
}

// paneSnapshot reads a full snapshot.
func (d *decBuf) paneSnapshot() PaneSnapshot {
	var s PaneSnapshot
	s.Generation = d.u64()
	s.FirstDocRow = d.u64()
	s.State = d.paneState()
	s.Clusters = d.clusters()
	s.Links = d.links()
	count := int(d.u16())
	if d.err != nil {
		return PaneSnapshot{}
	}
	if count != int(s.State.Rows) {
		d.fail(fmt.Errorf("%w: full snapshot has %d rows, grid has %d", ErrInvalidPayload, count, s.State.Rows))
		return PaneSnapshot{}
	}
	if count > MaxGridRows {
		d.fail(fmt.Errorf("%w: row count %d exceeds %d", ErrInvalidPayload, count, MaxGridRows))
		return PaneSnapshot{}
	}
	s.Rows = make([]CellRow, 0, count)
	for i := 0; i < count; i++ {
		row := d.cellRow()
		if d.err != nil {
			return PaneSnapshot{}
		}
		if row.Index != uint16(i) {
			d.fail(fmt.Errorf("%w: full snapshot row %d has index %d", ErrInvalidPayload, i, row.Index))
			return PaneSnapshot{}
		}
		s.Rows = append(s.Rows, row)
	}
	d.validateCells(s.Rows, s.Clusters, s.Links)
	if d.err != nil {
		return PaneSnapshot{}
	}
	return s
}

// paneDamage appends a damaged-row frame.
func (e *encBuf) paneDamage(m *PaneDamage) error {
	if len(m.Rows) > MaxRowsPerMessage {
		return fmt.Errorf("%w: damage row count %d exceeds %d", ErrInvalidPayload, len(m.Rows), MaxRowsPerMessage)
	}
	seen := make(map[uint16]struct{}, len(m.Rows))
	for _, row := range m.Rows {
		if row.Index >= m.State.Rows {
			return fmt.Errorf("%w: damage row index %d outside grid", ErrInvalidPayload, row.Index)
		}
		if _, ok := seen[row.Index]; ok {
			return fmt.Errorf("%w: duplicate damage row %d", ErrInvalidPayload, row.Index)
		}
		seen[row.Index] = struct{}{}
	}
	e.u64(m.Generation)
	if err := e.paneState(&m.State); err != nil {
		return err
	}
	if err := e.clusters(m.Clusters); err != nil {
		return err
	}
	if err := e.links(m.Links); err != nil {
		return err
	}
	e.u16(uint16(len(m.Rows)))
	for i := range m.Rows {
		if err := e.cellRow(m.Rows[i]); err != nil {
			return err
		}
	}
	return nil
}

// paneDamage reads a damaged-row frame.
func (d *decBuf) paneDamage() PaneDamage {
	var m PaneDamage
	m.Generation = d.u64()
	m.State = d.paneState()
	m.Clusters = d.clusters()
	m.Links = d.links()
	count := int(d.u16())
	if d.err != nil {
		return PaneDamage{}
	}
	if count > MaxRowsPerMessage {
		d.fail(fmt.Errorf("%w: damage row count %d exceeds %d", ErrInvalidPayload, count, MaxRowsPerMessage))
		return PaneDamage{}
	}
	if count > int(m.State.Rows) {
		d.fail(fmt.Errorf("%w: damage row count %d exceeds grid rows %d", ErrInvalidPayload, count, m.State.Rows))
		return PaneDamage{}
	}
	if count > (len(d.b)-d.off)/minRowBytes {
		d.fail(fmt.Errorf("%w: damage row count %d exceeds remaining bytes", ErrInvalidPayload, count))
		return PaneDamage{}
	}
	if count > 0 {
		m.Rows = make([]CellRow, 0, count)
	}
	seen := make(map[uint16]struct{}, count)
	for i := 0; i < count; i++ {
		row := d.cellRow()
		if d.err != nil {
			return PaneDamage{}
		}
		if row.Index >= m.State.Rows {
			d.fail(fmt.Errorf("%w: damage row index %d outside grid", ErrInvalidPayload, row.Index))
			return PaneDamage{}
		}
		if _, ok := seen[row.Index]; ok {
			d.fail(fmt.Errorf("%w: duplicate damage row %d", ErrInvalidPayload, row.Index))
			return PaneDamage{}
		}
		seen[row.Index] = struct{}{}
		m.Rows = append(m.Rows, row)
	}
	d.validateCells(m.Rows, m.Clusters, m.Links)
	if d.err != nil {
		return PaneDamage{}
	}
	return m
}

// paneHistory appends a history page.
func (e *encBuf) paneHistory(h *PaneHistory) error {
	if len(h.Rows) > MaxRowsPerMessage {
		return fmt.Errorf("%w: history row count %d exceeds %d", ErrInvalidPayload, len(h.Rows), MaxRowsPerMessage)
	}
	for i := range h.Rows {
		if h.Rows[i].Index != uint16(i) {
			return fmt.Errorf("%w: history row %d has index %d", ErrInvalidPayload, i, h.Rows[i].Index)
		}
	}
	e.u64(h.FirstDocRow)
	if err := e.clusters(h.Clusters); err != nil {
		return err
	}
	if err := e.links(h.Links); err != nil {
		return err
	}
	e.u16(uint16(len(h.Rows)))
	for i := range h.Rows {
		if err := e.cellRow(h.Rows[i]); err != nil {
			return err
		}
	}
	return nil
}

// paneHistory reads a history page.
func (d *decBuf) paneHistory() PaneHistory {
	var h PaneHistory
	h.FirstDocRow = d.u64()
	h.Clusters = d.clusters()
	h.Links = d.links()
	count := int(d.u16())
	if d.err != nil {
		return PaneHistory{}
	}
	if count > MaxRowsPerMessage {
		d.fail(fmt.Errorf("%w: history row count %d exceeds %d", ErrInvalidPayload, count, MaxRowsPerMessage))
		return PaneHistory{}
	}
	if count > (len(d.b)-d.off)/minRowBytes {
		d.fail(fmt.Errorf("%w: history row count %d exceeds remaining bytes", ErrInvalidPayload, count))
		return PaneHistory{}
	}
	if count > 0 {
		h.Rows = make([]CellRow, 0, count)
	}
	for i := 0; i < count; i++ {
		row := d.cellRow()
		if d.err != nil {
			return PaneHistory{}
		}
		if row.Index != uint16(i) {
			d.fail(fmt.Errorf("%w: history row %d has index %d", ErrInvalidPayload, i, row.Index))
			return PaneHistory{}
		}
		h.Rows = append(h.Rows, row)
	}
	d.validateCells(h.Rows, h.Clusters, h.Links)
	if d.err != nil {
		return PaneHistory{}
	}
	return h
}
