package vt

import (
	"fmt"
	"unicode"
	"unicode/utf8"
)

// DefaultScrollback is the number of lines retained by default.
const DefaultScrollback = 10000

// Resource caps for data the core hands back to its caller. Terminal output is
// untrusted, so a single Write cannot grow the reply buffer or the pending
// event queue without bound.
const (
	// maxReplyBytes bounds the bytes returned by one Write call.
	maxReplyBytes = 1 << 20
	// maxPendingEvents bounds the events queued for DrainEvents.
	maxPendingEvents = 1024
	// maxPendingImageBytes bounds the encoded image data referenced by queued
	// image events. Delete and move events carry no data and are not counted.
	maxPendingImageBytes = 64 << 20
)

// Line is one row of a grid or of the scrollback.
//
// Cells is owned by the screen. Callers may read it but must not modify it.
type Line struct {
	Cells    []Cell
	Wrapped  bool
	Prompt   PromptMark
	ExitCode int
}

type grid struct {
	lines []Line
	cols  int
	rows  int
}

func newLine(cols int, blank Cell) Line {
	cells := make([]Cell, cols)
	for i := range cells {
		cells[i] = blank
	}
	// ExitCode is -1 until OSC 133;D stores one, so RowExitCode and
	// ScrollbackExitCode can distinguish "unset" from "exited 0".
	return Line{Cells: cells, ExitCode: -1}
}

// resetLine reuses a cell slice for a fresh blank line, allocating only when
// the recycled storage is too small. Scrolling hands the evicted line back so
// a `yes`-style flood does not allocate one row per line.
func resetLine(cells []Cell, cols int, blank Cell) Line {
	if cap(cells) < cols {
		cells = make([]Cell, cols)
	} else {
		cells = cells[:cols]
	}
	for i := range cells {
		cells[i] = blank
	}
	return Line{Cells: cells, ExitCode: -1}
}

func newGrid(cols, rows int, blank Cell) grid {
	g := grid{cols: cols, rows: rows, lines: make([]Line, rows)}
	for i := range g.lines {
		g.lines[i] = newLine(cols, blank)
	}
	return g
}

// scrollback is a ring buffer of lines that have scrolled off the primary grid.
type scrollback struct {
	lines []Line
	start int
	max   int
	// total counts every line pushed, including lines dropped because the
	// buffer is disabled or full. It lets the UI keep selections stable when
	// old lines are evicted.
	total int
}

// push adds l and returns the line whose cell storage became unreferenced, if
// any. A ring-buffer eviction and a disabled scrollback both free a row that
// the caller can recycle instead of allocating a fresh one.
func (r *scrollback) push(l Line) *Line {
	r.total++
	if r.max <= 0 {
		return &l
	}
	if len(r.lines) < r.max {
		r.lines = append(r.lines, l)
		return nil
	}
	old := r.lines[r.start]
	r.lines[r.start] = l
	r.start = (r.start + 1) % r.max
	return &old
}

func (r *scrollback) len() int { return len(r.lines) }

func (r *scrollback) at(i int) *Line {
	if i < 0 || i >= len(r.lines) {
		return nil
	}
	return &r.lines[(r.start+i)%len(r.lines)]
}

func (r *scrollback) clear() {
	r.lines = nil
	r.start = 0
	r.total = 0
}

// clearRetained drops the retained lines but keeps the cumulative push
// counter. ED 3 (and DECSED 3) clear the scrollback without resetting the
// document, so selections and image placements keep their absolute coordinates.
func (r *scrollback) clearRetained() {
	r.lines = nil
	r.start = 0
}

func (r *scrollback) resize(maxLines int) {
	if maxLines < 0 {
		maxLines = 0
	}
	if maxLines == r.max {
		return
	}
	old := make([]Line, r.len())
	for i := range old {
		old[i] = *r.at(i)
	}
	if maxLines < len(old) {
		old = old[len(old)-maxLines:]
	}
	r.lines = old
	r.start = 0
	r.max = maxLines
}

// Damage describes rows that changed since the last frame.
type Damage struct {
	Full bool
	Rows []int
}

// CursorStyle is stored separately because Cursor is a value returned to the
// renderer.
type cursorState struct {
	x, y        int
	pendingWrap bool
}

type savedState struct {
	cursor  cursorState
	pen     Pen
	charset int
	origin  bool
}

type pendingCluster struct {
	valid   bool
	x, y    int
	r       rune
	cluster string
	width   uint8
}

// Screen is a headless terminal: a parser plus a screen model.
//
// It is not safe for concurrent use. Feed output from one goroutine with
// Write; the renderer should copy what it needs under the caller's lock.
type Screen struct {
	cols, rows int

	primary  grid
	alt      grid
	usingAlt bool

	scrollback scrollback

	cursor cursorState
	// Each screen has its own saved cursor state (DECSC/DECRC; xterm
	// SaveRestoreCursor_AltVsMain).
	savedMain   savedState
	savedAlt    savedState
	cursorStyle CursorStyle

	pen   Pen
	modes Modes

	// extraModes tracks DEC private modes that have no behavior yet but must
	// report their state through DECRQM. ansiModes does the same for ANSI modes.
	extraModes [128]bool
	ansiModes  [32]bool
	// savedModes holds mode values captured by XTSAVE (CSI ? Pm s) for
	// XTRESTORE (CSI ? Pm r). A missing key means nothing was saved.
	savedModes map[int]bool
	// XTSMTITLE encodings for OSC title updates and the WINOPS 20/21
	// title report (hex when set, UTF-8 otherwise).
	titleSetHex   bool
	titleQueryHex bool
	// conformanceLevel is the VT level selected by DECSCL (1–5). It gates
	// features that were added at higher levels (DECRQM, DECSLRM, DECNCSM).
	conformanceLevel int
	// sclControls is the DECSCL 7/8-bit control parameter for DECRQSS.
	sclControls int
	// Values tracked only for DECRQSS reporting (DECSLPP, DECSNLS,
	// DECSASD, DECSSDT, DECSACE).
	linesPerPage     int
	linesPerScreen   int
	statusDisplay    int
	statusLineType   int
	attrChangeExtent int
	// Window state modeled for XTWINOPS: iconified, position, maximize and
	// fullscreen save slots, and the title stacks.
	iconified  bool
	winX, winY int
	savedCols  int
	savedRows  int
	fullscreen bool
	titleStack []titleSave

	palette       Palette
	defaultFG     Color
	defaultBG     Color
	defaultCursor Color
	initialFG     Color
	initialBG     Color
	initialCursor Color
	// colorsConfigured is set once a caller (session.Config.Init) supplies
	// theme colors; a later RIS restores those instead of built-in defaults.
	colorsConfigured bool
	// configuredPalette snapshots the palette that was current when
	// SetDefaultColors was called (config applies the theme palette first).
	// OSC 104 and RIS restore this instead of the built-in palette.
	configuredPalette Palette
	paletteConfigured bool
	special           [16]Color

	tabs []bool

	// Scroll margins, inclusive.
	top, bottom int
	left, right int

	charsets [4]byte
	charset  int // active G set: 0 = G0, 1 = G1

	clusters    *clusterTable
	links       *linkTable
	currentLink uint32

	pending     pendingCluster
	placeholder placeholderState
	// suppressRevWrap is set by NEL: xterm does not reverse-wrap back over a
	// line reached by NEL until something is written or the cursor moves.
	suppressRevWrap bool

	parser parser

	utf8buf [utf8.UTFMax]byte
	utf8n   int

	replies []byte
	events  []Event
	// pendingImageBytes counts the image payload bytes referenced by events
	// that have not been drained yet.
	pendingImageBytes int

	// Inline graphics state. Kit transferred images are kept by id for later
	// kitty a=p placements; image numbers (the kitty I key) resolve to the
	// newest image created with that number. The other fields assemble chunked
	// transfers.
	kittyImages       map[uint32]storedImage
	kittyImageNumbers map[uint32]uint32
	nextKittyImageID  uint32
	kittyVirtual      map[virtualKey]virtualPlacement
	imageStoreBytes   int
	kittyChunk        kittyTransfer
	itermChunk        itermTransfer
	// sixelPalette holds the DEC sixel color registers. They persist across
	// sequences (applications may define a map once) and reset on RIS/DECSTR.
	sixelPalette    [256][3]byte
	imagePlacements []screenImagePlacement
	nextImageKey    uint32
	// imagePlaced records that the application may hold image placements, so
	// a reset emits a clear event without changing event counts for sessions
	// that never used graphics.
	imagePlaced bool

	dirty     []bool
	fullDirty bool

	title, iconTitle, cwd string

	lastPrinted rune
	lastCluster string

	cellW, cellH int
	kittyStack   []int

	// Scratch buffers reused by scrolling, damage extraction and reflow. They
	// are owned by the screen and never returned to callers except through the
	// documented TakeDamage lifetime.
	linePool   []Line
	damageRows []int
	reflowAll  []Line
	reflowOut  []Line
}

// New creates a screen of the given size. The minimum is 1x1.
func New(cols, rows int) *Screen {
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	s := &Screen{
		cols:          cols,
		rows:          rows,
		palette:       DefaultPalette(),
		defaultFG:     RGBColor(0xe5, 0xe5, 0xe5),
		defaultBG:     RGBColor(0x1a, 0x1a, 0x1a),
		defaultCursor: RGBColor(0xe5, 0xe5, 0xe5),
		clusters:      newClusterTable(),
		links:         newLinkTable(),
	}
	s.charsets = [4]byte{'B', 'B', 'B', 'B'}
	s.scrollback.max = DefaultScrollback
	s.sixelPalette = defaultSixelPalette()
	s.initialFG, s.initialBG, s.initialCursor = s.defaultFG, s.defaultBG, s.defaultCursor
	for i := range s.special {
		s.special[i] = RGBColor(0xff, 0xff, 0xff)
	}
	s.resetState()
	s.primary = newGrid(cols, rows, defaultBlankCell())
	s.alt = newGrid(cols, rows, defaultBlankCell())
	s.dirty = make([]bool, rows)
	s.fullDirty = true
	return s
}

// Size returns the visible grid dimensions.
func (s *Screen) Size() (cols, rows int) { return s.cols, s.rows }

// Cursor returns the cursor state.
func (s *Screen) Cursor() Cursor {
	return Cursor{
		X:       s.cursor.x,
		Y:       s.cursor.y,
		Visible: s.modes.CursorVisible,
		Style:   s.cursorStyle,
		Blink:   s.modes.CursorBlink,
	}
}

// Modes returns a copy of the current mode state.
func (s *Screen) Modes() Modes { return s.modes }

// ReverseVideo reports whether DECSCNM (mode 5) is set.
func (s *Screen) ReverseVideo() bool { return s.modes.ReverseVideo }

// Title returns the last title set by OSC 0/2.
func (s *Screen) Title() string { return s.title }

// IconTitle returns the last title set by OSC 0/1.
func (s *Screen) IconTitle() string { return s.iconTitle }

// CWD returns the last URI set by OSC 7.
func (s *Screen) CWD() string { return s.cwd }

// PaletteColor returns a palette entry.
func (s *Screen) PaletteColor(i uint8) Color { return s.palette[i] }

// SetPaletteColor replaces a palette entry. Only RGB colors are accepted.
func (s *Screen) SetPaletteColor(i uint8, c Color) {
	if c.Mode != ColorRGB {
		return
	}
	s.palette[i] = c
	s.markAllDirty()
}

// SpecialColor returns xterm's special color i (0-15), used by OSC 5 and OSC 4
// indices at and above 256.
func (s *Screen) SpecialColor(i int) Color {
	if i < 0 || i >= len(s.special) {
		return DefaultColor()
	}
	return s.special[i]
}

// SetSpecialColor replaces a special color entry.
func (s *Screen) SetSpecialColor(i int, c Color) {
	if i < 0 || i >= len(s.special) || c.Mode != ColorRGB {
		return
	}
	s.special[i] = c
	s.markAllDirty()
}

// ResetSpecialColors restores all special colors, or the listed indices.
func (s *Screen) ResetSpecialColors(indices []int) {
	if len(indices) == 0 {
		for i := range s.special {
			s.special[i] = RGBColor(0xff, 0xff, 0xff)
		}
		s.markAllDirty()
		return
	}
	for _, i := range indices {
		if i >= 0 && i < len(s.special) {
			s.special[i] = RGBColor(0xff, 0xff, 0xff)
		}
	}
	s.markAllDirty()
}

// DefaultColors returns the current default foreground, background and cursor
// colors (OSC 10/11/12).
func (s *Screen) DefaultColors() (fg, bg, cursor Color) {
	return s.defaultFG, s.defaultBG, s.defaultCursor
}

// Hyperlink resolves an OSC 8 link id stored on a cell.
func (s *Screen) Hyperlink(id uint32) (Hyperlink, bool) { return s.links.get(id) }

// CellText returns the text of a cell, resolving grapheme clusters.
func (s *Screen) CellText(c Cell) string {
	if c.Width == 0 || c.Image != 0 {
		return ""
	}
	if c.Cluster != 0 {
		if text := s.clusters.get(c.Cluster); text != "" {
			return text
		}
	}
	if c.Rune == 0 {
		return " "
	}
	return string(c.Rune)
}

// CellAt returns the cell at x,y on the visible screen.
func (s *Screen) CellAt(x, y int) Cell {
	g := s.grid()
	if x < 0 || x >= g.cols || y < 0 || y >= g.rows {
		return Cell{}
	}
	return g.lines[y].Cells[x]
}

// Row returns row y of the visible screen. The slice is read-only.
func (s *Screen) Row(y int) []Cell {
	g := s.grid()
	if y < 0 || y >= g.rows {
		return nil
	}
	return g.lines[y].Cells
}

// RowWrapped reports whether row y wrapped into the next line.
func (s *Screen) RowWrapped(y int) bool {
	g := s.grid()
	if y < 0 || y >= g.rows {
		return false
	}
	return g.lines[y].Wrapped
}

// RowPrompt returns the shell-integration marks stored on row y.
func (s *Screen) RowPrompt(y int) PromptMark {
	g := s.grid()
	if y < 0 || y >= g.rows {
		return 0
	}
	return g.lines[y].Prompt
}

// RowExitCode returns the shell-integration exit code stored on row y, or -1
// when the row exists but carries no OSC 133;D code.
func (s *Screen) RowExitCode(y int) int {
	g := s.grid()
	if y < 0 || y >= g.rows {
		return -1
	}
	return g.lines[y].ExitCode
}

// ScrollbackLen returns the number of retained scrollback lines.
func (s *Screen) ScrollbackLen() int { return s.scrollback.len() }

// ScrollbackRow returns scrollback line i (0 = oldest). Read-only.
func (s *Screen) ScrollbackRow(i int) []Cell {
	l := s.scrollback.at(i)
	if l == nil {
		return nil
	}
	return l.Cells
}

// ScrollbackWrapped reports whether scrollback line i (0 = oldest) soft-wrapped
// into the next line.
func (s *Screen) ScrollbackWrapped(i int) bool {
	l := s.scrollback.at(i)
	if l == nil {
		return false
	}
	return l.Wrapped
}

// ScrollbackPrompt returns the shell-integration marks stored on scrollback
// line i (0 = oldest).
func (s *Screen) ScrollbackPrompt(i int) PromptMark {
	l := s.scrollback.at(i)
	if l == nil {
		return 0
	}
	return l.Prompt
}

// ScrollbackExitCode returns the shell-integration exit code stored on
// scrollback line i (0 = oldest), or -1 when the line does not exist.
func (s *Screen) ScrollbackExitCode(i int) int {
	l := s.scrollback.at(i)
	if l == nil {
		return -1
	}
	return l.ExitCode
}

// ScrollbackTotal counts lines pushed into the scrollback since the screen was
// last reset, including lines dropped when the buffer is disabled or full. It
// only ever grows during normal output and lets selection code notice eviction.
func (s *Screen) ScrollbackTotal() int { return s.scrollback.total }

// TakeDamage returns changed rows and resets the damage set. The Rows slice is
// owned by the screen and remains valid until the next TakeDamage call; callers
// that need to keep it must copy.
func (s *Screen) TakeDamage() Damage {
	d := Damage{Full: s.fullDirty}
	if !d.Full {
		s.damageRows = s.damageRows[:0]
		for y, dirty := range s.dirty {
			if dirty {
				s.damageRows = append(s.damageRows, y)
			}
		}
		d.Rows = s.damageRows
	}
	s.fullDirty = false
	clear(s.dirty)
	return d
}

// DrainEvents returns and clears pending application-level events. The
// returned events and any image data they reference remain valid and are
// immutable; draining releases the core's pending image byte budget even if
// the caller keeps the slice.
func (s *Screen) DrainEvents() []Event {
	s.pendingImageBytes = 0
	if len(s.events) == 0 {
		return nil
	}
	e := s.events
	s.events = nil
	return e
}

// SetScrollback changes the scrollback limit and trims the oldest lines.
func (s *Screen) SetScrollback(maxLines int) { s.scrollback.resize(maxLines) }

// SetCursorStyle sets the initial cursor style and blink flag. Applications can
// still override it with DECSCUSR.
func (s *Screen) SetCursorStyle(style CursorStyle, blink bool) {
	s.cursorStyle = style
	s.modes.CursorBlink = blink
	s.markRow(s.cursor.y)
}

// SetCellSize records the cell size in pixels, used by window reports.
func (s *Screen) SetCellSize(pxW, pxH int) {
	s.cellW, s.cellH = pxW, pxH
}

// SetDefaultColors overrides the theme default colors. OSC 110/111/112 reset to
// these values. Callers that also provide a theme palette (session.Config.Init
// calls SetPaletteColor first) get that palette captured here so RIS and
// ResetPalette can restore it instead of the built-in xterm palette.
func (s *Screen) SetDefaultColors(fg, bg, cursor Color) {
	s.defaultFG = fg
	s.defaultBG = bg
	s.defaultCursor = cursor
	s.initialFG = fg
	s.initialBG = bg
	s.initialCursor = cursor
	s.configuredPalette = s.palette
	s.paletteConfigured = true
	s.colorsConfigured = true
	s.fullDirty = true
}

// ConfiguredPalette returns the palette captured by SetDefaultColors, or the
// built-in xterm palette when no theme palette has been supplied. OSC 104
// resets entries from this table so an application's palette reset cannot
// discard the user's theme.
func (s *Screen) ConfiguredPalette() Palette {
	if s.paletteConfigured {
		return s.configuredPalette
	}
	return DefaultPalette()
}

// ResetPalette restores every palette entry to the configured palette. This is
// the behavior OSC 104 with no indices needs.
func (s *Screen) ResetPalette() {
	s.palette = s.ConfiguredPalette()
	s.markAllDirty()
}

// ResetPaletteColor restores one palette entry to the configured palette. This
// is the behavior OSC 104;i needs.
func (s *Screen) ResetPaletteColor(i uint8) {
	if s.paletteConfigured {
		s.palette.Set(i, s.configuredPalette[i])
	} else {
		s.palette.Set(i, DefaultPalette()[i])
	}
	s.markAllDirty()
}

// Reset performs a full terminal reset (RIS).
func (s *Screen) Reset() { s.reset() }

func (s *Screen) grid() *grid {
	if s.usingAlt {
		return &s.alt
	}
	return &s.primary
}

func (s *Screen) resetState() {
	clear(s.extraModes[:])
	clear(s.ansiModes[:])
	s.modes = Modes{
		AutoWrap:           true,
		Autorepeat:         true,
		CursorVisible:      true,
		GraphemeClustering: true,
		MouseEncoding:      MouseEncodingX10,
	}
	s.pen.Reset()
	s.cursor = cursorState{}
	s.savedMain = savedState{}
	s.savedAlt = savedState{}
	s.savedModes = nil
	s.titleSetHex = false
	s.titleQueryHex = false
	s.conformanceLevel = 5
	s.sclControls = 0
	s.linesPerPage = s.rows
	s.linesPerScreen = s.rows
	s.statusDisplay = 0
	s.statusLineType = 0
	s.attrChangeExtent = 0
	s.iconified = false
	s.winX, s.winY = 0, 0
	s.savedCols, s.savedRows = 0, 0
	s.fullscreen = false
	s.titleStack = s.titleStack[:0]
	s.cursorStyle = CursorBlock
	s.top, s.bottom = 0, s.rows-1
	s.left, s.right = 0, s.cols-1
	s.resetTabs()
	s.pending.valid = false
	s.parser.reset()
	s.utf8n = 0
	s.currentLink = 0
	s.kittyStack = s.kittyStack[:0]
	s.lastPrinted = 0
	s.lastCluster = ""
	s.placeholder = placeholderState{}
}

func (s *Screen) reset() {
	// DECCOLM's 132-column mode is a screen width, so a full reset returns
	// to the default 80 columns (RIS_ResetDECCOLM).
	if s.extraModes[3] && s.cols != 80 {
		s.cols = 80
	}
	s.scrollback.clear()
	// A full reset drops application palette changes but keeps the palette the
	// theme configured (or the built-in xterm palette when none was supplied).
	s.palette = s.ConfiguredPalette()
	for i := range s.special {
		s.special[i] = RGBColor(0xff, 0xff, 0xff)
	}
	s.defaultFG = RGBColor(0xe5, 0xe5, 0xe5)
	s.defaultBG = RGBColor(0x1a, 0x1a, 0x1a)
	s.defaultCursor = RGBColor(0xe5, 0xe5, 0xe5)
	if !s.colorsConfigured {
		s.initialFG, s.initialBG, s.initialCursor = s.defaultFG, s.defaultBG, s.defaultCursor
	} else {
		s.defaultFG, s.defaultBG, s.defaultCursor = s.initialFG, s.initialBG, s.initialCursor
	}
	s.title, s.iconTitle, s.cwd = "", "", ""
	s.charsets = [4]byte{'B', 'B', 'B', 'B'}
	s.charset = 0
	s.usingAlt = false
	s.sixelPalette = defaultSixelPalette()
	s.resetState()
	// Cluster and link ids are indices into tables owned by the screen; a reset
	// drops the grid, so the tables must be dropped with it.
	s.clusters.clear()
	s.links.clear()
	hadImages := s.imagePlaced || len(s.kittyImages) > 0 || s.kittyChunk.active || s.itermChunk.active
	s.clearImages()
	if hadImages {
		s.emit(Event{Kind: EventImage, Image: &ImageEvent{Action: ImageDeleteAll}})
	}
	s.primary = newGrid(s.cols, s.rows, defaultBlankCell())
	s.alt = newGrid(s.cols, s.rows, defaultBlankCell())
	s.dirty = make([]bool, s.rows)
	s.fullDirty = true
}

// softReset implements DECSTR: reset modes and attributes, keep contents.
func (s *Screen) softReset() {
	mouse := s.modes.MouseMode
	enc := s.modes.MouseEncoding
	s.modes = Modes{
		AutoWrap:           true,
		Autorepeat:         true,
		CursorVisible:      true,
		GraphemeClustering: true,
		MouseMode:          mouse,
		MouseEncoding:      enc,
	}
	s.pen.Reset()
	s.top, s.bottom = 0, s.rows-1
	s.left, s.right = 0, s.cols-1
	s.cursorStyle = CursorBlock
	s.pending.valid = false
	s.placeholder = placeholderState{}
	s.currentLink = 0
	s.resetTabs()
	clear(s.extraModes[:])
	clear(s.ansiModes[:])
	s.sixelPalette = defaultSixelPalette()
	// DECSTR resets the saved cursor to home without moving the cursor
	// (SaveRestoreCursor_Reset).
	s.savedMain = savedState{}
	s.savedAlt = savedState{}
	s.markAllDirty()
}

// eraseCell is the cell written by erase-like operations (ED, EL, ECH, ICH,
// DCH, and the rectangle ops). Like xterm's ClearCells it carries the current
// foreground and background colors but no visual attributes.
func (s *Screen) eraseCell() Cell {
	return Cell{Rune: ' ', Width: 1, FG: s.pen.FG, BG: s.pen.BG}
}

// lineBlankCell is the fill for inserted, deleted and scrolled-in lines. xterm
// applies the current colors to those only when a color has been selected;
// otherwise the new line uses the default colors. Attributes are never applied.
func (s *Screen) lineBlankCell() Cell {
	if s.pen.FG.Mode != ColorDefault || s.pen.BG.Mode != ColorDefault {
		return Cell{Rune: ' ', Width: 1, FG: s.pen.FG, BG: s.pen.BG}
	}
	return Cell{Rune: ' ', Width: 1}
}

// defaultBlankCell is an unstyled blank, used for fresh grids and for padding
// added by a resize.
func defaultBlankCell() Cell { return Cell{Rune: ' ', Width: 1} }

func (s *Screen) resetTabs() {
	s.tabs = make([]bool, s.cols)
	for x := 8; x < s.cols; x += 8 {
		s.tabs[x] = true
	}
}

// resizeTabs keeps application tab stops across a width change. Existing
// columns keep their value; only columns added by the resize get the default
// every-8 stop. A height-only resize leaves tabs untouched.
func (s *Screen) resizeTabs(cols int) {
	old := s.tabs
	s.tabs = make([]bool, cols)
	copy(s.tabs, old)
	for x := len(old); x < cols; x++ {
		if x > 0 && x%8 == 0 {
			s.tabs[x] = true
		}
	}
}

func (s *Screen) markRow(y int) {
	if y >= 0 && y < len(s.dirty) {
		s.dirty[y] = true
	}
}

func (s *Screen) markRows(from, to int) {
	if from < 0 {
		from = 0
	}
	if to >= len(s.dirty) {
		to = len(s.dirty) - 1
	}
	for y := from; y <= to; y++ {
		s.dirty[y] = true
	}
}

func (s *Screen) markAllDirty() { s.fullDirty = true }

// invalidatePending drops the pending-wrap flag and the pending grapheme
// cluster. Any operation that rewrites cells out from under the write cursor
// must call it: otherwise a subsequent print can wrap early or extend a cluster
// that no longer sits at the remembered coordinates.
func (s *Screen) invalidatePending() {
	s.cursor.pendingWrap = false
	s.pending.valid = false
}

func (s *Screen) replyf(format string, args ...any) {
	if len(s.replies) >= maxReplyBytes {
		return
	}
	// Format into a temporary so a reply that would cross the cap is dropped
	// whole instead of leaving a truncated sequence.
	msg := fmt.Appendf(nil, format, args...)
	if len(s.replies)+len(msg) > maxReplyBytes {
		return
	}
	s.replies = append(s.replies, msg...)
}

// emit queues one event. It reports whether the event was queued; callers that
// keep state mirrored by the application (image placements) must not record it
// when emit returns false. The event and its payload are immutable once queued:
// the core never rewrites Data.
func (s *Screen) emit(e Event) bool {
	if len(s.events) >= maxPendingEvents {
		return false
	}
	if e.Kind == EventImage && e.Image != nil && len(e.Image.Data) > 0 {
		if s.pendingImageBytes+len(e.Image.Data) > maxPendingImageBytes {
			return false
		}
		s.pendingImageBytes += len(e.Image.Data)
	}
	s.events = append(s.events, e)
	return true
}

// --- cursor ---------------------------------------------------------------

func (s *Screen) clampCursor() {
	if s.cursor.x < 0 {
		s.cursor.x = 0
	}
	if s.cursor.x >= s.cols {
		s.cursor.x = s.cols - 1
	}
	if s.cursor.y < 0 {
		s.cursor.y = 0
	}
	if s.cursor.y >= s.rows {
		s.cursor.y = s.rows - 1
	}
}

func (s *Screen) setCursor(x, y int) {
	oldX, oldY := s.cursor.x, s.cursor.y
	s.cursor.x, s.cursor.y = x, y
	s.clampCursor()
	s.cursor.pendingWrap = false
	s.pending.valid = false
	s.suppressRevWrap = false
	if oldX != s.cursor.x || oldY != s.cursor.y {
		s.markRow(oldY)
		s.markRow(s.cursor.y)
	}
}

// moveCursor moves by a delta and clamps to the screen.
func (s *Screen) moveCursor(dx, dy int) {
	s.setCursor(s.cursor.x+dx, s.cursor.y+dy)
}

func (s *Screen) cursorHome() {
	if s.modes.Origin {
		s.setCursor(s.left, s.top)
		return
	}
	s.setCursor(0, 0)
}

// savedSlot returns the saved-cursor slot for the active screen. Main and alt
// keep independent state, as xterm does.
func (s *Screen) savedSlot() *savedState {
	if s.usingAlt {
		return &s.savedAlt
	}
	return &s.savedMain
}

func (s *Screen) saveCursor() {
	*s.savedSlot() = savedState{
		cursor:  s.cursor,
		pen:     s.pen,
		charset: s.charset,
		origin:  s.modes.Origin,
	}
}

func (s *Screen) restoreCursor() {
	saved := s.savedSlot()
	oldY := s.cursor.y
	s.cursor = saved.cursor
	s.cursor.pendingWrap = false
	s.pen = saved.pen
	s.charset = saved.charset
	s.modes.Origin = saved.origin
	// savedAlt is deliberately not reflowed (the alternate screen is a
	// fixed-size cell buffer), so clamp here in case a resize shrank the grid
	// after the position was saved. savedMain is already remapped by
	// reflowPrimary and lands in range; this clamp is a no-op for it.
	s.clampCursor()
	s.pending.valid = false
	s.markRow(oldY)
	s.markRow(s.cursor.y)
}

// --- tabs -----------------------------------------------------------------

// backspace moves left, optionally wrapping to the previous line's right
// margin when reverse wraparound (mode 45) and autowrap are enabled.
func (s *Screen) backspace() {
	s.pending.valid = false
	suppress := s.suppressRevWrap
	s.suppressRevWrap = false

	if s.cursor.pendingWrap {
		s.cursor.pendingWrap = false
		if s.modes.ReverseWrap && s.modes.AutoWrap {
			s.markRow(s.cursor.y)
			return
		}
		if s.cursor.x > s.left {
			s.cursor.x--
		}
		s.markRow(s.cursor.y)
		return
	}
	if s.cursor.x > s.left {
		s.cursor.x--
		s.markRow(s.cursor.y)
		return
	}
	if s.cursor.x < s.left && s.cursor.x > 0 {
		s.cursor.x--
		s.markRow(s.cursor.y)
		return
	}
	if !s.modes.ReverseWrap || !s.modes.AutoWrap || suppress {
		return
	}
	if s.cursor.y == s.top {
		s.cursor.y = s.bottom
		s.cursor.x = s.right
		s.markRow(s.cursor.y)
		return
	}
	if s.cursor.y > 0 {
		s.cursor.y--
		s.cursor.x = s.right
		s.markRow(s.cursor.y)
	}
}

// moveBack applies n backspace moves; CUB uses it when reverse wrap is active.
// The count is clamped to the number of cells on the screen: a larger request
// wraps back over the same cells, while a cross-line reverse wrap must be able
// to traverse several rows.
func (s *Screen) moveBack(n int) {
	if limit := s.cols * s.rows; n > limit {
		n = limit
	}
	if n < 1 {
		return
	}
	// Fast path for the common full-screen cursor with no pending wrap. Reverse
	// wrap walks the screen cyclically; without it CUB stops at the left edge
	// of the current row instead of crossing into the previous one.
	if s.left == 0 && s.right == s.cols-1 && s.top == 0 && s.bottom == s.rows-1 &&
		!s.cursor.pendingWrap && !s.suppressRevWrap {
		total := s.cols * s.rows
		pos := s.cursor.y*s.cols + s.cursor.x
		oldY := s.cursor.y
		if s.modes.ReverseWrap && s.modes.AutoWrap {
			pos = ((pos-n)%total + total) % total
		} else if rowStart := s.cursor.y * s.cols; pos-n < rowStart {
			pos = rowStart
		} else {
			pos -= n
		}
		y, x := pos/s.cols, pos%s.cols
		s.cursor.x, s.cursor.y = x, y
		s.pending.valid = false
		s.markRow(oldY)
		s.markRow(y)
		return
	}
	for i := 0; i < n; i++ {
		s.backspace()
	}
}

func (s *Screen) tabForward(n int) {
	s.pending.valid = false
	if s.cursor.pendingWrap {
		if s.modes.MoreFix {
			s.cursor.pendingWrap = false
			s.cursor.x = s.left
			s.lineFeed()
		} else {
			// A tab at the wrap position does not wrap the line.
			s.markRow(s.cursor.y)
			return
		}
	}
	if n < 1 {
		n = 1
	}
	// A tab can advance at most to the right margin, so anything beyond one
	// screen width is redundant.
	if n > s.cols {
		n = s.cols
	}
	limit := s.right
	if limit >= s.cols {
		limit = s.cols - 1
	}
	for i := 0; i < n; i++ {
		x := s.cursor.x + 1
		for x < limit && !s.tabs[x] {
			x++
		}
		if x > limit {
			x = limit
		}
		s.cursor.x = x
	}
	s.cursor.pendingWrap = false
	s.markRow(s.cursor.y)
}

func (s *Screen) tabBackward(n int) {
	if n < 1 {
		n = 1
	}
	if n > s.cols {
		n = s.cols
	}
	for i := 0; i < n; i++ {
		x := s.cursor.x - 1
		for x > 0 && !s.tabs[x] {
			x--
		}
		if x < 0 {
			x = 0
		}
		s.cursor.x = x
	}
	s.cursor.pendingWrap = false
	s.pending.valid = false
	s.markRow(s.cursor.y)
}

func (s *Screen) setTabStop() {
	if s.cursor.x >= 0 && s.cursor.x < len(s.tabs) {
		s.tabs[s.cursor.x] = true
	}
}

func (s *Screen) clearTabStops(mode int) {
	switch mode {
	case 0:
		if s.cursor.x >= 0 && s.cursor.x < len(s.tabs) {
			s.tabs[s.cursor.x] = false
		}
	case 3:
		clear(s.tabs)
	}
}

// --- vertical movement ----------------------------------------------------

func (s *Screen) markLineWrapped(y int) {
	g := s.grid()
	if y >= 0 && y < g.rows {
		g.lines[y].Wrapped = true
		s.markRow(y)
	}
}

func (s *Screen) lineFeed() {
	s.finalizePlaceholder()
	s.pending.valid = false
	s.cursor.pendingWrap = false
	s.suppressRevWrap = false
	if s.cursor.y == s.bottom {
		if s.regionalMargins() && (s.cursor.x < s.left || s.cursor.x > s.right) {
			return
		}
		s.scrollUp(1)
	} else if s.cursor.y < s.rows-1 {
		s.cursor.y++
		s.markRow(s.cursor.y)
	}
	if s.modes.NewLineMode {
		s.cursor.x = s.left
		s.cursor.pendingWrap = false
	}
}

func (s *Screen) reverseIndex() {
	s.pending.valid = false
	s.cursor.pendingWrap = false
	if s.cursor.y == s.top {
		if s.regionalMargins() && (s.cursor.x < s.left || s.cursor.x > s.right) {
			return
		}
		s.scrollDown(1)
	} else if s.cursor.y > 0 {
		s.cursor.y--
		s.markRow(s.cursor.y)
	}
}

// nextLine implements NEL: carriage return plus line feed. Whether a scroll
// happens is decided from the cursor's original column, so a NEL issued
// outside the left/right margins moves to the margin without scrolling.
func (s *Screen) nextLine() {
	origX := s.cursor.x
	outside := s.regionalMargins() && (origX < s.left || origX > s.right)

	if !s.modes.Origin && origX < s.left {
		s.cursor.x = 0
	} else {
		s.cursor.x = s.left
	}
	s.cursor.pendingWrap = false
	s.pending.valid = false
	s.suppressRevWrap = true

	if s.cursor.y == s.bottom {
		if !outside {
			s.scrollUp(1)
		}
	} else if s.cursor.y < s.rows-1 {
		s.cursor.y++
		s.markRow(s.cursor.y)
	}
	if s.modes.NewLineMode {
		s.cursor.x = s.left
	}
}

func (s *Screen) scrollUp(n int) {
	s.invalidatePending()
	g := s.grid()
	top, bottom := s.top, s.bottom
	if top < 0 {
		top = 0
	}
	if bottom >= g.rows {
		bottom = g.rows - 1
	}
	if top > bottom {
		return
	}
	if n < 1 {
		n = 1
	}
	if n > bottom-top+1 {
		n = bottom - top + 1
	}
	if s.regionalMargins() {
		s.scrollRegionUp(g, top, bottom, n)
		return
	}
	fullScreen := top == 0 && bottom == g.rows-1
	blank := s.lineBlankCell()

	// Collect the rows whose cell storage becomes unreferenced. A full-screen
	// primary scroll hands its top rows to the scrollback (which may evict an
	// older line); every other scroll drops its top rows. Reusing those cells
	// removes one row allocation per scrolled line.
	s.linePool = s.linePool[:0]
	if fullScreen && !s.usingAlt {
		// Every old row either moves up or goes to the scrollback, so only an
		// evicted (or dropped, when scrollback is disabled) line is free.
		for i := 0; i < n; i++ {
			if evicted := s.scrollback.push(g.lines[top+i]); evicted != nil {
				s.linePool = append(s.linePool, *evicted)
			}
		}
	} else {
		s.linePool = append(s.linePool, g.lines[top:top+n]...)
	}

	copy(g.lines[top:bottom+1-n], g.lines[top+n:bottom+1])
	for i := 0; i < n; i++ {
		y := bottom - n + 1 + i
		if i < len(s.linePool) {
			g.lines[y] = resetLine(s.linePool[i].Cells, g.cols, blank)
		} else {
			g.lines[y] = newLine(g.cols, blank)
		}
	}
	s.markRows(top, bottom)
}

func (s *Screen) scrollDown(n int) {
	s.invalidatePending()
	g := s.grid()
	top, bottom := s.top, s.bottom
	if top < 0 {
		top = 0
	}
	if bottom >= g.rows {
		bottom = g.rows - 1
	}
	if top > bottom {
		return
	}
	if n < 1 {
		n = 1
	}
	if n > bottom-top+1 {
		n = bottom - top + 1
	}
	if s.regionalMargins() {
		s.scrollRegionDown(g, top, bottom, n)
		return
	}
	blank := s.lineBlankCell()
	// The bottom rows are shifted out of the grid and freed; reuse their cells
	// for the blank rows opening at the top.
	s.linePool = s.linePool[:0]
	s.linePool = append(s.linePool, g.lines[bottom-n+1:bottom+1]...)
	copy(g.lines[top+n:bottom+1], g.lines[top:bottom+1-n])
	for i := 0; i < n; i++ {
		y := top + i
		if i < len(s.linePool) {
			g.lines[y] = resetLine(s.linePool[i].Cells, g.cols, blank)
		} else {
			g.lines[y] = newLine(g.cols, blank)
		}
	}
	s.markRows(top, bottom)
}

// scrollRegionUp shifts only the left/right margin columns, preserving cells
// outside the margins on each row. The rows move as a block, so the cost is one
// pass over the region regardless of n.
func (s *Screen) scrollRegionUp(g *grid, top, bottom, n int) {
	blank := s.lineBlankCell()
	left, right := s.left, s.right
	for y := top; y <= bottom-n; y++ {
		copy(g.lines[y].Cells[left:right+1], g.lines[y+n].Cells[left:right+1])
	}
	for y := bottom - n + 1; y <= bottom; y++ {
		row := g.lines[y].Cells
		for x := left; x <= right && x < len(row); x++ {
			row[x] = blank
		}
	}
	for y := top; y <= bottom; y++ {
		fixWideLine(g.lines[y].Cells, blank)
	}
	s.markRows(top, bottom)
}

// scrollRegionDown is the reverse of scrollRegionUp.
func (s *Screen) scrollRegionDown(g *grid, top, bottom, n int) {
	blank := s.lineBlankCell()
	left, right := s.left, s.right
	for y := bottom; y >= top+n; y-- {
		copy(g.lines[y].Cells[left:right+1], g.lines[y-n].Cells[left:right+1])
	}
	for y := top; y < top+n; y++ {
		row := g.lines[y].Cells
		for x := left; x <= right && x < len(row); x++ {
			row[x] = blank
		}
	}
	for y := top; y <= bottom; y++ {
		fixWideLine(g.lines[y].Cells, blank)
	}
	s.markRows(top, bottom)
}

func (s *Screen) insertLines(n int) {
	y := s.cursor.y
	if y < s.top || y > s.bottom {
		return
	}
	if n < 1 {
		n = 1
	}
	if n > s.bottom-y+1 {
		n = s.bottom - y + 1
	}
	if s.regionalMargins() && (s.cursor.x < s.left || s.cursor.x > s.right) {
		return
	}
	g := s.grid()
	if s.regionalMargins() {
		for yy := s.bottom; yy >= y+n; yy-- {
			copy(g.lines[yy].Cells[s.left:s.right+1], g.lines[yy-n].Cells[s.left:s.right+1])
		}
		blank := s.lineBlankCell()
		for yy := y; yy < y+n; yy++ {
			for x := s.left; x <= s.right; x++ {
				g.lines[yy].Cells[x] = blank
			}
		}
		// Scrolling only part of each row can split a wide glyph straddling a
		// margin; blank any orphaned half so the grid stays consistent.
		for yy := y; yy <= s.bottom; yy++ {
			fixWideLine(g.lines[yy].Cells, blank)
		}
	} else {
		copy(g.lines[y+n:s.bottom+1], g.lines[y:s.bottom+1-n])
		for i := 0; i < n; i++ {
			g.lines[y+i] = newLine(g.cols, s.lineBlankCell())
		}
	}
	s.markRows(y, s.bottom)
	s.cursor.x = s.left
	s.invalidatePending()
}

func (s *Screen) deleteLines(n int) {
	y := s.cursor.y
	if y < s.top || y > s.bottom {
		return
	}
	if n < 1 {
		n = 1
	}
	if n > s.bottom-y+1 {
		n = s.bottom - y + 1
	}
	if s.regionalMargins() && (s.cursor.x < s.left || s.cursor.x > s.right) {
		return
	}
	g := s.grid()
	if s.regionalMargins() {
		for yy := y; yy <= s.bottom-n; yy++ {
			copy(g.lines[yy].Cells[s.left:s.right+1], g.lines[yy+n].Cells[s.left:s.right+1])
		}
		blank := s.lineBlankCell()
		for yy := s.bottom - n + 1; yy <= s.bottom; yy++ {
			for x := s.left; x <= s.right; x++ {
				g.lines[yy].Cells[x] = blank
			}
		}
		for yy := y; yy <= s.bottom; yy++ {
			fixWideLine(g.lines[yy].Cells, blank)
		}
	} else {
		copy(g.lines[y:s.bottom+1-n], g.lines[y+n:s.bottom+1])
		for i := s.bottom - n + 1; i <= s.bottom; i++ {
			g.lines[i] = newLine(g.cols, s.lineBlankCell())
		}
	}
	s.markRows(y, s.bottom)
	s.cursor.x = s.left
	s.invalidatePending()
}

// regionalMargins reports whether left/right margins are active and narrower
// than the full screen.
func (s *Screen) regionalMargins() bool {
	return s.modes.LeftRightMargin && (s.left > 0 || s.right < s.cols-1)
}

// --- horizontal editing ---------------------------------------------------

func (s *Screen) insertChars(n int) {
	s.invalidatePending()
	y := s.cursor.y
	x := s.cursor.x
	if y < 0 || y >= s.rows || x < 0 || x > s.right {
		return
	}
	if s.regionalMargins() && (x < s.left || x > s.right) {
		return
	}
	if n < 1 {
		n = 1
	}
	if n > s.right-x+1 {
		n = s.right - x + 1
	}
	g := s.grid()
	line := &g.lines[y]
	copy(line.Cells[x+n:s.right+1], line.Cells[x:s.right+1-n])
	for i := x; i < x+n; i++ {
		line.Cells[i] = s.eraseCell()
	}
	fixWideLine(line.Cells, s.eraseCell())
	s.markRow(y)
}

func (s *Screen) deleteChars(n int) {
	s.invalidatePending()
	y := s.cursor.y
	x := s.cursor.x
	if y < 0 || y >= s.rows || x < 0 || x > s.right {
		return
	}
	if s.regionalMargins() && (x < s.left || x > s.right) {
		return
	}
	if n < 1 {
		n = 1
	}
	if n > s.right-x+1 {
		n = s.right - x + 1
	}
	g := s.grid()
	line := &g.lines[y]
	copy(line.Cells[x:s.right+1-n], line.Cells[x+n:s.right+1])
	for i := s.right - n + 1; i <= s.right; i++ {
		line.Cells[i] = s.eraseCell()
	}
	fixWideLine(line.Cells, s.eraseCell())
	s.markRow(y)
}

func (s *Screen) eraseChars(n int) {
	s.invalidatePending()
	y := s.cursor.y
	x := s.cursor.x
	if y < 0 || y >= s.rows || x < 0 || x >= s.cols {
		return
	}
	if n < 1 {
		n = 1
	}
	// ECH ignores the left/right margins.
	limit := s.cols - 1
	if n > limit-x+1 {
		n = limit - x + 1
	}
	g := s.grid()
	line := &g.lines[y]
	for i := x; i < x+n; i++ {
		if line.Cells[i].Attr&AttrProtected != 0 {
			continue
		}
		line.Cells[i] = s.eraseCell()
	}
	repairWideLine(line.Cells, s.eraseCell())
	s.markRow(y)
}

func fixWideLine(cells []Cell, blank Cell) {
	for i := 0; i < len(cells); i++ {
		switch cells[i].Width {
		case 2:
			if i+1 < len(cells) && cells[i+1].Width == 0 {
				i++
				continue
			}
			cells[i] = blank
		case 0:
			if i == 0 || cells[i-1].Width != 2 {
				cells[i] = blank
			}
		}
	}
}

// isProtectedCell reports whether an erase must skip c. ISO SPA/EPA and DECSCA
// protection are tracked separately but both block the matching erase.
func isProtectedCell(c Cell) bool {
	return c.Attr&(AttrProtected|AttrDecProtected) != 0
}

// repairWideLine keeps a protected wide glyph whole and then blanks any
// orphaned half. A continuation cell carries no attribute bits, so a selective
// erase that skips the protected base still blanks the continuation; without
// this repair fixWideLine would blank the protected base as an orphan.
func repairWideLine(cells []Cell, blank Cell) {
	for i := 0; i < len(cells); i++ {
		if cells[i].Width == 2 && isProtectedCell(cells[i]) {
			if i+1 < len(cells) && cells[i+1].Width != 0 {
				cells[i+1] = Cell{Width: 0, BG: cells[i].BG, Link: cells[i].Link}
			}
		}
	}
	fixWideLine(cells, blank)
}

// --- erase ----------------------------------------------------------------

func (s *Screen) eraseDisplay(mode int) {
	g := s.grid()
	blank := s.eraseCell()
	x, y := s.cursor.x, s.cursor.y
	switch mode {
	case 0:
		s.eraseCellsInLine(y, x, g.cols-1)
		for yy := y + 1; yy < g.rows; yy++ {
			s.clearLine(&g.lines[yy], blank)
		}
		s.markRows(y, g.rows-1)
	case 1:
		for yy := 0; yy < y; yy++ {
			s.clearLine(&g.lines[yy], blank)
		}
		s.eraseCellsInLine(y, 0, x)
		s.markRows(0, y)
	case 2:
		for yy := 0; yy < g.rows; yy++ {
			s.clearLine(&g.lines[yy], blank)
		}
		s.markAllDirty()
	case 3:
		if !s.usingAlt {
			s.clearScrollback()
		}
	}
	s.invalidatePending()
}

// clearScrollback implements ED 3: drop the retained scrollback without
// resetting the document. ScrollbackTotal stays monotonic so selections and
// image anchors keep their absolute coordinates. Image placements that lived
// in the cleared lines are deleted and the application is told about each one.
func (s *Screen) clearScrollback() {
	evicted := s.scrollback.total - s.scrollback.len()
	sbLen := s.scrollback.len()
	kept := s.imagePlacements[:0]
	for _, p := range s.imagePlacements {
		if !p.alt && p.row-evicted < sbLen {
			s.emit(Event{Kind: EventImage, Image: &ImageEvent{Action: ImageDelete, Key: p.key}})
			continue
		}
		kept = append(kept, p)
	}
	s.imagePlacements = kept
	s.scrollback.clearRetained()
}

func (s *Screen) eraseLine(mode int) {
	g := s.grid()
	y := s.cursor.y
	switch mode {
	case 0:
		s.eraseCellsInLine(y, s.cursor.x, g.cols-1)
	case 1:
		s.eraseCellsInLine(y, 0, s.cursor.x)
	case 2:
		s.clearLine(&g.lines[y], s.eraseCell())
	}
	s.markRow(y)
	s.invalidatePending()
}

// clearLine blanks a line in place so repeated erases do not allocate.
func (s *Screen) clearLine(line *Line, blank Cell) {
	for i := range line.Cells {
		if line.Cells[i].Attr&AttrProtected != 0 {
			continue
		}
		line.Cells[i] = blank
	}
	repairWideLine(line.Cells, blank)
	line.Wrapped = false
	line.Prompt = 0
	line.ExitCode = -1
}

func (s *Screen) eraseCellsInLine(y, from, to int) {
	g := s.grid()
	if y < 0 || y >= g.rows {
		return
	}
	if from < 0 {
		from = 0
	}
	if to >= g.cols {
		to = g.cols - 1
	}
	if from > to {
		return
	}
	line := &g.lines[y]
	blank := s.eraseCell()
	for x := from; x <= to; x++ {
		if line.Cells[x].Attr&AttrProtected != 0 {
			continue
		}
		line.Cells[x] = blank
	}
	repairWideLine(line.Cells, blank)
}

// --- printing -------------------------------------------------------------

func (s *Screen) printASCII(b byte) {
	// A normal byte ends a Unicode image placeholder's diacritic run.
	if s.placeholder.active {
		s.finalizePlaceholder()
	}
	r := rune(b)
	if set := s.charsets[s.charset]; set == '0' && b >= 0x5f && b <= 0x7e {
		r = decGraphics[b-0x5f]
	}
	s.placeText(r, "", 1)
}

func (s *Screen) printRune(r rune) {
	if r == 0 {
		return
	}
	if r == kittyPlaceholderRune {
		s.finalizePlaceholder()
		s.startPlaceholder()
		return
	}
	if s.placeholder.active {
		if index, ok := kittyDiacriticIndex(r); ok {
			s.addPlaceholderDiacritic(index)
			return
		}
		s.finalizePlaceholder()
	}
	if r <= 0x7f {
		s.printASCII(byte(r))
		return
	}
	// Mode 2027 controls whether runes are grouped into grapheme clusters. With
	// it reset, each rune is placed on its own (a combining mark becomes a
	// one-cell glyph) instead of extending the previously written cell.
	if s.modes.GraphemeClustering && s.pending.valid && r > 0x7f && s.canExtendCluster(r) {
		if s.tryExtendCluster(r) {
			return
		}
	}
	w := runeWidth(r)
	if w == 0 {
		// With clustering enabled, a mark that would exceed the per-cluster
		// caps is dropped rather than spilling into separate cells.
		if s.modes.GraphemeClustering && s.pending.valid {
			base := s.pending.cluster
			if base == "" {
				base = string(s.pending.r)
			}
			if clusterAtLimit(base, r) {
				return
			}
		}
		// With clustering disabled, a zero-width mark still joins the cell that
		// was just printed; it simply does not widen it. Without this, an
		// accent after "e" would land on the blank cell after the cursor and
		// diverge from xterm and line editors.
		if !s.modes.GraphemeClustering && s.attachPendingZeroWidth(r) {
			return
		}
		// A zero-width mark joins the cell under the cursor without occupying a
		// column, whether or not grapheme clustering is enabled. This matches
		// wcwidth and keeps line editors' cursor math aligned.
		if s.attachCombining(r) {
			return
		}
		// No cell to attach to: drop it rather than consume a column.
		return
	}
	s.placeText(r, "", w)
}

// attachPendingZeroWidth joins a zero-width rune to the cell that was just
// printed, without changing its width. It is the mode-2027-off counterpart of
// tryExtendCluster: accents and ZWJ/variation selectors attach in place, but
// regional indicators and other base runes stay separate cells for wcwidth
// alignment.
func (s *Screen) attachPendingZeroWidth(r rune) bool {
	if !s.pending.valid {
		return false
	}
	base := s.pending.cluster
	if base == "" {
		base = string(s.pending.r)
	}
	if clusterAtLimit(base, r) {
		return false
	}
	candidate := base + string(r)
	if !isSingleCluster(candidate) {
		return false
	}
	g := s.grid()
	y, x := s.pending.y, s.pending.x
	if y < 0 || y >= g.rows || x < 0 || x >= g.cols || g.lines[y].Cells[x].Width == 0 {
		return false
	}
	cell := &g.lines[y].Cells[x]
	cell.Rune = firstRune(candidate)
	cell.Cluster = s.clusters.intern(candidate)
	s.pending.cluster = candidate
	s.pending.r = cell.Rune
	s.markRow(y)
	return true
}

// attachCombining joins a zero-width mark to the cell at the cursor. It is the
// fallback when no base was just written, so CUP followed by a combining mark
// accents the cell under the cursor instead of dropping the mark.
func (s *Screen) attachCombining(r rune) bool {
	g := s.grid()
	x, y := s.cursor.x, s.cursor.y
	if y < 0 || y >= g.rows || x < 0 || x >= g.cols {
		return false
	}
	c := &g.lines[y].Cells[x]
	if c.Width == 0 {
		return false
	}
	base := s.CellText(*c)
	if base == "" {
		base = " "
	}
	if clusterAtLimit(base, r) {
		return false
	}
	candidate := base + string(r)
	if !isSingleCluster(candidate) {
		return false
	}
	c.Cluster = s.clusters.intern(candidate)
	c.Rune = firstRune(candidate)
	s.pending = pendingCluster{valid: true, x: x, y: y, r: c.Rune, cluster: candidate, width: c.Width}
	s.markRow(y)
	return true
}

// canExtendCluster is a cheap pre-check that avoids building candidate
// clusters for ordinary text (the common CJK case). tryExtendCluster still
// makes the final decision with the grapheme rules.
func (s *Screen) canExtendCluster(r rune) bool {
	if canExtendRune(r) {
		return true
	}
	last := s.pendingLastRune()
	if last == 0x200d { // after ZWJ: emoji sequences continue
		return true
	}
	// A mark can end a cluster that a following base still joins (Indic
	// conjuncts); the grapheme check will reject false positives.
	return unicode.IsMark(last)
}

func canExtendRune(r rune) bool {
	switch {
	case unicode.IsMark(r):
		return true
	case r == 0x200c || r == 0x200d: // ZWNJ, ZWJ
		return true
	case r >= 0xfe00 && r <= 0xfe0f: // variation selectors
		return true
	case r >= 0xe0100 && r <= 0xe01ef: // variation selectors supplement
		return true
	case r >= 0x1f3fb && r <= 0x1f3ff: // emoji modifiers
		return true
	case r >= 0x1f1e6 && r <= 0x1f1ff: // regional indicators
		return true
	case r >= 0xe0020 && r <= 0xe007f: // emoji tag sequences
		return true
	case r >= 0x1100 && r <= 0x11ff: // Hangul jamo
		return true
	case r >= 0xa960 && r <= 0xa97f:
		return true
	case r >= 0xd7b0 && r <= 0xd7ff:
		return true
	}
	return false
}

// alwaysExtends reports whether r is a grapheme Extend or ZWJ rune (UAX #29
// rule GB9), which attaches to the preceding cluster without a segmentation
// check. Spacing marks, regional indicators and Hangul jamo are excluded
// because they can form or resize a cluster.
func alwaysExtends(r rune) bool {
	switch {
	case unicode.IsMark(r):
		return true
	case r == 0x200c || r == 0x200d: // ZWNJ, ZWJ
		return true
	case r >= 0xfe00 && r <= 0xfe0f: // variation selectors
		return true
	case r >= 0xe0100 && r <= 0xe01ef: // variation selectors supplement
		return true
	case r >= 0x1f3fb && r <= 0x1f3ff: // emoji modifiers
		return true
	case r >= 0xe0020 && r <= 0xe007f: // emoji tag sequences
		return true
	}
	return false
}

// stableWidthExtend reports whether attaching r keeps the cluster width. It is
// a subset of alwaysExtends: variation selectors and emoji modifiers can switch
// a cluster between text and emoji presentation (one or two columns), so they
// still take the width pass.
func stableWidthExtend(r rune) bool {
	switch {
	case r >= 0xfe00 && r <= 0xfe0f: // variation selectors switch presentation
		return false
	case r >= 0xe0100 && r <= 0xe01ef: // variation selectors supplement
		return false
	case unicode.Is(unicode.Mn, r), unicode.Is(unicode.Me, r):
		return true
	case r == 0x200c || r == 0x200d: // ZWNJ, ZWJ
		return true
	case r >= 0xe0020 && r <= 0xe007f: // emoji tag sequences
		return true
	}
	return false
}

// clusterAtLimit reports whether appending r to base would exceed the
// per-cluster caps. It runs before isSingleCluster, whose cost grows with the
// candidate string, so a combining-mark flood cannot create O(n^2) work.
func clusterAtLimit(base string, r rune) bool {
	if len(base)+utf8.RuneLen(r) > maxClusterBytes {
		return true
	}
	return utf8.RuneCountInString(base) >= maxClusterRunes
}

func (s *Screen) pendingLastRune() rune {
	if s.pending.cluster != "" {
		r, _ := utf8.DecodeLastRuneInString(s.pending.cluster)
		return r
	}
	return s.pending.r
}

func (s *Screen) tryExtendCluster(r rune) bool {
	base := s.pending.cluster
	if base == "" {
		base = string(s.pending.r)
	}
	if clusterAtLimit(base, r) {
		return false
	}
	candidate := base + string(r)
	var newW uint8
	if alwaysExtends(r) {
		if stableWidthExtend(r) {
			// Combining marks, ZWNJ/ZWJ and emoji tags attach without changing
			// the cluster width (UAX #29 rule GB9), so no Unicode pass is
			// needed. Variation selectors and emoji modifiers still take the
			// width pass below because they can switch presentation.
			newW = s.pending.width
		} else {
			newW = clusterWidth(candidate)
		}
	} else {
		// One segmentation pass both validates the cluster and gives its width.
		w, ok := singleClusterWidth(candidate)
		if !ok {
			return false
		}
		newW = w
	}
	if newW == 0 {
		newW = s.pending.width
	}

	g := s.grid()
	if s.pending.y < 0 || s.pending.y >= g.rows {
		return false
	}
	line := &g.lines[s.pending.y]
	x := s.pending.x
	if x < 0 || x >= g.cols || line.Cells[x].Width == 0 {
		return false
	}
	if newW == 2 && x+1 >= g.cols {
		newW = 1
	}

	line.Cells[x].Rune = firstRune(candidate)
	line.Cells[x].Cluster = s.clusters.intern(candidate)
	oldW := s.pending.width
	line.Cells[x].Width = newW

	if newW > oldW {
		// The new continuation column may land on the base of another wide
		// glyph, orphaning its continuation one column further right. Clear
		// that displaced continuation before overwriting the base, then repair
		// any other half that the widening exposed.
		if x+1 < g.cols && line.Cells[x+1].Width == 2 && x+2 < g.cols {
			line.Cells[x+2] = s.eraseCell()
		}
		for i := int(oldW); i < int(newW); i++ {
			if x+i < g.cols {
				line.Cells[x+i] = Cell{Width: 0, BG: line.Cells[x].BG, Link: line.Cells[x].Link}
			}
		}
		fixWideLine(line.Cells, s.eraseCell())
		s.cursor.x += int(newW - oldW)
		if s.cursor.x > s.right {
			s.cursor.x = s.right
			s.cursor.pendingWrap = true
		}
	} else if newW < oldW {
		for i := int(newW); i < int(oldW); i++ {
			if x+i < g.cols {
				line.Cells[x+i] = s.eraseCell()
			}
		}
		fixWideLine(line.Cells, s.eraseCell())
		if s.cursor.x > x+int(newW) {
			s.cursor.x = x + int(newW)
		}
	}

	s.pending.cluster = candidate
	s.pending.r = firstRune(candidate)
	s.pending.width = newW
	s.markRow(s.pending.y)
	return true
}

func (s *Screen) placeText(r rune, cluster string, w uint8) {
	if w == 0 {
		return
	}
	if s.cursor.pendingWrap {
		s.cursor.pendingWrap = false
		if s.modes.AutoWrap {
			s.markLineWrapped(s.cursor.y)
			s.cursor.x = s.left
			s.lineFeed()
		} else {
			s.cursor.x = s.right
		}
	}
	if w == 2 && s.cursor.x >= s.right {
		if s.modes.AutoWrap {
			s.markLineWrapped(s.cursor.y)
			s.cursor.x = s.left
			s.lineFeed()
		} else {
			// A double-width glyph that does not fit at the right edge
			// is dropped when auto-wrap is off (xterm's WriteText).
			return
		}
	}
	if s.modes.Insert {
		s.insertChars(int(w))
	}

	g := s.grid()
	y := s.cursor.y
	if y < 0 || y >= g.rows {
		return
	}
	line := &g.lines[y]
	x := s.cursor.x
	if x < 0 {
		x = 0
	}
	if x >= g.cols {
		x = g.cols - 1
	}

	// Overwriting either half of an existing wide cell must clear the other
	// half. Check every cell the new glyph covers: a wide glyph can start on
	// the first half of an old one, which leaves the old continuation behind
	// at x+2.
	end := x + int(w)
	if end > g.cols {
		end = g.cols
	}
	for i := x; i < end; i++ {
		switch line.Cells[i].Width {
		case 2:
			if i+1 < g.cols {
				line.Cells[i+1] = s.eraseCell()
			}
		case 0:
			if i > 0 {
				line.Cells[i-1] = s.eraseCell()
			}
		}
	}

	var clusterID uint32
	if cluster != "" {
		clusterID = s.clusters.intern(cluster)
	}
	cell := Cell{
		Rune:      r,
		Width:     w,
		Attr:      s.pen.Attr,
		Underline: s.pen.Underline,
		FG:        s.pen.FG,
		BG:        s.pen.BG,
		UL:        s.pen.UL,
		Cluster:   clusterID,
		Link:      s.currentLink,
	}
	if w == 2 && x+1 < g.cols {
		line.Cells[x] = cell
		line.Cells[x+1] = Cell{Width: 0, BG: cell.BG, Link: cell.Link}
	} else {
		line.Cells[x] = cell
	}

	s.markRow(y)
	s.cursor.x = x + int(w)
	if s.cursor.x > s.right {
		s.cursor.x = s.right
		s.cursor.pendingWrap = true
	}
	s.pending = pendingCluster{valid: true, x: x, y: y, r: r, cluster: cluster, width: w}
	s.suppressRevWrap = false
	s.lastPrinted = r
	s.lastCluster = cluster
}

func (s *Screen) repeatLast(n int) {
	if n < 1 {
		n = 1
	}
	// Repeating more cells than the screen holds cannot produce anything the
	// visible grid can show and would let a single CSI burn arbitrary time.
	if limit := s.cols * s.rows; n > limit {
		n = limit
	}
	text := s.lastCluster
	r := s.lastPrinted
	if r == 0 {
		return
	}
	w := clusterWidth(text)
	if text == "" {
		w = runeWidth(r)
	}
	for i := 0; i < n; i++ {
		if w == 0 {
			return
		}
		s.placeText(r, text, w)
	}
}

// --- margins and alt screen ----------------------------------------------

func (s *Screen) setMargins(top, bottom int) {
	if top < 0 {
		top = 0
	}
	if bottom >= s.rows {
		bottom = s.rows - 1
	}
	if top >= bottom {
		return
	}
	s.top, s.bottom = top, bottom
	s.cursorHome()
	s.markAllDirty()
}

func (s *Screen) resetMargins() {
	s.top, s.bottom = 0, s.rows-1
	s.left, s.right = 0, s.cols-1
}

func (s *Screen) setLeftRightMargins(left, right int) {
	if left < 0 {
		left = 0
	}
	if right >= s.cols {
		right = s.cols - 1
	}
	if left >= right {
		return
	}
	s.left, s.right = left, right
	s.cursorHome()
	s.markAllDirty()
}

func (s *Screen) setAltScreen(on bool) {
	if s.usingAlt == on {
		return
	}
	s.usingAlt = on
	s.modes.AlternateScreen = on
	s.invalidatePending()
	// Placements belong to the screen that displayed them. The application
	// clears its copy on the same transition; emit the matching delete so the
	// core and the UI cannot drift apart.
	if len(s.imagePlacements) > 0 || s.imagePlaced {
		s.imagePlacements = nil
		s.imagePlaced = false
		s.emit(Event{Kind: EventImage, Image: &ImageEvent{Action: ImageDeleteAll}})
	}
	s.markAllDirty()
}

func (s *Screen) clearAltScreen() {
	s.alt = newGrid(s.cols, s.rows, s.eraseCell())
	s.markAllDirty()
}

// --- resize ---------------------------------------------------------------

// Resize changes the visible grid. A width change reflows the primary screen
// and its scrollback: soft-wrapped runs (lines joined by Line.Wrapped) become
// logical lines that are rewrapped at the new width, while unwrapped lines are
// truncated or padded. A height-only change keeps the old truncate/pad
// behavior because the wraps cannot change.
//
// The alternate screen is never reflowed. It has no scrollback (see
// docs/ARCHITECTURE.md), applications repaint it after SIGWINCH, and xterm
// treats it as a fixed-size cell buffer, so it keeps the truncate/pad path.
func (s *Screen) Resize(cols, rows int) {
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	if cols == s.cols && rows == s.rows {
		return
	}
	oldCols := s.cols
	cursorY, cursorX := s.cursor.y, s.cursor.x

	s.cols, s.rows = cols, rows
	s.resizeGrid(&s.alt, cols, rows)
	switch {
	case cols == oldCols:
		// Height-only resize: no wrap can change. Growing appends blank rows;
		// shrinking pushes the top rows into the scrollback and keeps the
		// newest rows (and their prompt/exit metadata) on screen, which is
		// what xterm does. The alternate screen has no scrollback, so its grid
		// keeps the simple truncate/pad path above.
		drop := 0
		if rows < len(s.primary.lines) {
			drop = len(s.primary.lines) - rows
			for i := 0; i < drop; i++ {
				s.scrollback.push(s.primary.lines[i])
			}
			s.primary.lines = append([]Line(nil), s.primary.lines[drop:]...)
			s.primary.cols, s.primary.rows = cols, rows
		} else {
			s.resizeGrid(&s.primary, cols, rows)
		}
		for i := 0; i < s.scrollback.len(); i++ {
			line := s.scrollback.at(i)
			line.Cells = resizeCells(line.Cells, cols, defaultBlankCell())
			fixWideLine(line.Cells, defaultBlankCell())
		}
		if !s.usingAlt {
			s.cursor.y = max(s.cursor.y-drop, 0)
		}
		// The saved cursor is a primary-screen position too. Image anchors are
		// monotonic document rows (push count + cursor row), so pushing top
		// rows and moving the cursor up by the same amount leaves them valid.
		s.savedMain.cursor.y = min(max(s.savedMain.cursor.y-drop, 0), rows-1)
		s.clampCursor()
	case s.usingAlt:
		// Reflow the hidden primary screen and scrollback so leaving the
		// alternate screen shows correctly rewrapped content. The live cursor
		// is the alt cursor, which is not part of the primary reflow, so it is
		// only clamped. savedMain still belongs to the primary document and is
		// remapped; savedAlt belongs to the fixed-size alternate cell buffer,
		// so it is never reflowed. restoreCursor clamps it to the current
		// bounds instead (see reflowPrimary and restoreCursor).
		_, _, savedY, savedX, moved := s.reflowPrimary(cols, rows,
			reflowCursor{y: -1},
			reflowCursor{y: s.savedMain.cursor.y, x: s.savedMain.cursor.x},
			s.imageAnchors())
		s.applyMovedImages(moved)
		s.savedMain.cursor.y, s.savedMain.cursor.x = savedY, savedX
		s.clampCursor()
	default:
		y, x, savedY, savedX, moved := s.reflowPrimary(cols, rows,
			reflowCursor{y: cursorY, x: cursorX},
			reflowCursor{y: s.savedMain.cursor.y, x: s.savedMain.cursor.x},
			s.imageAnchors())
		s.applyMovedImages(moved)
		s.cursor.y, s.cursor.x = y, x
		s.cursor.pendingWrap = false
		s.savedMain.cursor.y, s.savedMain.cursor.x = savedY, savedX
		s.clampCursor()
	}
	s.dirty = make([]bool, rows)
	s.fullDirty = true
	// Keep application tab stops; only columns added by the resize get the
	// default stops. A height-only resize leaves the table untouched.
	if cols != oldCols {
		s.resizeTabs(cols)
	}
	s.top, s.bottom = 0, rows-1
	s.left, s.right = 0, cols-1
	s.invalidatePending()
}

func (s *Screen) resizeGrid(g *grid, cols, rows int) {
	for len(g.lines) < rows {
		g.lines = append(g.lines, newLine(cols, defaultBlankCell()))
	}
	if len(g.lines) > rows {
		g.lines = g.lines[:rows]
	}
	for i := range g.lines {
		g.lines[i].Cells = resizeCells(g.lines[i].Cells, cols, defaultBlankCell())
		fixWideLine(g.lines[i].Cells, defaultBlankCell())
	}
	g.cols, g.rows = cols, rows
}

// reflowCursor names a position in the visible primary grid before a resize.
// A negative y means the position is not remapped.
type reflowCursor struct {
	y, x int
}

// reflowAnchor is one position to remap through a logical-line rewrap. off is
// its source cell offset in the joined cell stream; row and col receive the
// packed position (-1 when the offset was not emitted).
type reflowAnchor struct {
	off      int
	row, col int
}

// reflowPrimary rewraps the primary grid and scrollback to cols columns.
//
// live and saved locate positions in the visible primary grid before the
// resize; a negative y means that position is not remapped. The live cursor is
// remapped only when the primary screen is active. savedMain is part of the
// primary document and is remapped even while the alternate screen is visible.
// savedAlt is not handled here: the alternate screen is a fixed-size cell
// buffer that is never reflowed, so restoreCursor clamps its saved position to
// the current bounds instead.
//
// It returns the remapped positions in the visible grid. A position that is
// not found keeps its input coordinates. Logical lines are runs of consecutive
// lines joined by Line.Wrapped. Only such runs are rewrapped; a lone line is
// truncated or padded. Prompt and ExitCode metadata is kept on the first
// segment of a rewrapped logical line.
func (s *Screen) reflowPrimary(cols, rows int, live, saved reflowCursor, extra []reflowCursor) (liveY, liveX, savedY, savedX int, extraOut []reflowCursor) {
	blank := defaultBlankCell()
	sbLen := s.scrollback.len()
	all := s.reflowAll[:0]
	if cap(all) < sbLen+len(s.primary.lines) {
		all = make([]Line, 0, sbLen+len(s.primary.lines))
	}
	for i := 0; i < sbLen; i++ {
		all = append(all, *s.scrollback.at(i))
	}
	all = append(all, s.primary.lines...)

	cursorAbs := -1
	if live.y >= 0 && live.y < len(s.primary.lines) {
		cursorAbs = sbLen + live.y
	}
	// The saved slot stores raw screen coordinates. If an earlier height-only
	// resize left it out of range, clamp it to the last source line so it is
	// still mapped rather than silently retained.
	savedAbs := -1
	if saved.y >= 0 {
		y := min(max(saved.y, 0), len(s.primary.lines)-1)
		savedAbs = sbLen + y
	}

	out := s.reflowOut[:0]
	if cap(out) < len(all) {
		out = make([]Line, 0, len(all))
	}
	cursorLine, cursorCol := -1, -1
	savedLine, savedCol := -1, -1
	extraOut = make([]reflowCursor, len(extra))
	for i := range extraOut {
		extraOut[i].y = -1
	}
	for i := 0; i < len(all); {
		start := i
		for i < len(all) && all[i].Wrapped && i+1 < len(all) {
			i++
		}
		end := i
		i = end + 1

		if start == end {
			// Not part of a soft-wrapped run: truncate or pad in place.
			cells := resizeCells(all[start].Cells, cols, blank)
			fixWideLine(cells, blank)
			if cursorAbs == start {
				cursorLine = len(out)
				cursorCol = min(max(live.x, 0), cols-1)
			}
			if savedAbs == start {
				savedLine = len(out)
				savedCol = min(max(saved.x, 0), cols-1)
			}
			for i, pos := range extra {
				if pos.y == start {
					extraOut[i] = reflowCursor{y: len(out), x: min(max(pos.x, 0), cols-1)}
				}
			}
			out = append(out, Line{
				Cells:    cells,
				Prompt:   all[start].Prompt,
				ExitCode: all[start].ExitCode,
			})
			continue
		}

		// Join the wrapped segments into one logical cell stream.
		total := 0
		for j := start; j <= end; j++ {
			total += len(all[j].Cells)
		}
		stream := make([]Cell, 0, total)
		for j := start; j <= end; j++ {
			stream = append(stream, all[j].Cells...)
		}

		offsetOf := func(pos reflowCursor, abs int) int {
			off := 0
			for j := start; j < abs; j++ {
				off += len(all[j].Cells)
			}
			off += min(max(pos.x, 0), len(all[abs].Cells))
			if total > 0 && off >= total {
				off = total - 1
			}
			return off
		}
		anchors := make([]reflowAnchor, 2+len(extra))
		for k := range anchors {
			anchors[k].off = -1
		}
		if cursorAbs >= start && cursorAbs <= end {
			anchors[0].off = offsetOf(live, cursorAbs)
		}
		if savedAbs >= start && savedAbs <= end {
			anchors[1].off = offsetOf(saved, savedAbs)
		}
		for k, pos := range extra {
			if pos.y >= start && pos.y <= end {
				anchors[2+k].off = offsetOf(pos, pos.y)
			}
		}

		// Trailing default blanks are padding, not content. Keep them only
		// when a remapped position sits in the padding so its logical
		// position survives; content after the positions always wins.
		trimmed := trimReflowBlanks(stream)
		maxOff := -1
		for k := range anchors {
			maxOff = max(maxOff, anchors[k].off)
		}
		if maxOff >= 0 && maxOff >= len(trimmed) {
			if maxOff+1 < len(stream) {
				stream = stream[:maxOff+1]
			}
		} else {
			stream = trimmed
		}

		base := len(out)
		segs := reflowCells(stream, cols, blank, anchors)
		for k, cells := range segs {
			line := Line{Cells: cells, Wrapped: k < len(segs)-1, ExitCode: -1}
			if k == 0 {
				line.Prompt = all[start].Prompt
				line.ExitCode = all[start].ExitCode
			}
			out = append(out, line)
		}
		if anchors[0].off >= 0 {
			if anchors[0].row >= 0 {
				cursorLine, cursorCol = base+anchors[0].row, anchors[0].col
			} else {
				// The logical line had no mapped cell; sit on the blank row
				// that reflowCells emits for it.
				cursorLine, cursorCol = base, 0
			}
		}
		if anchors[1].off >= 0 {
			if anchors[1].row >= 0 {
				savedLine, savedCol = base+anchors[1].row, anchors[1].col
			} else {
				savedLine, savedCol = base, 0
			}
		}
		for k := range extra {
			a := anchors[2+k]
			if a.off < 0 {
				continue
			}
			if a.row >= 0 {
				extraOut[k] = reflowCursor{y: base + a.row, x: a.col}
			} else {
				extraOut[k] = reflowCursor{y: base, x: 0}
			}
		}
	}

	// Anchor the viewport at the newest lines, then move it so the live cursor
	// is visible. The saved cursor never moves the viewport; if its line fell
	// into the scrollback it is clamped to the visible area below.
	//
	// Moving the split up to a cursor that is above the bottom-anchored window
	// is only safe when the rows that then fall off the bottom are default
	// padding. If they carry content, the newest lines must stay visible (the
	// visible window always reaches the end of the stream) and the cursor
	// clamps to the top row instead of silently dropping those rows.
	newestSplit := max(len(out)-rows, 0)
	split := newestSplit
	if cursorLine >= 0 {
		switch {
		case cursorLine < split:
			if reflowPaddingOnly(out[cursorLine+rows:]) {
				split = cursorLine
			}
		case cursorLine >= split+rows:
			split = cursorLine - rows + 1
		}
	}
	split = min(max(split, 0), len(out))

	sb := out[:split]
	dropped := 0
	if s.scrollback.max <= 0 {
		sb = nil
		dropped = split
	} else if len(sb) > s.scrollback.max {
		dropped = len(sb) - s.scrollback.max
		sb = sb[len(sb)-s.scrollback.max:]
	}
	for i := range extraOut {
		if extraOut[i].y < 0 {
			continue
		}
		// Rows below the visible window were dropped to keep the cursor
		// visible (only default padding is ever dropped). An anchor there no
		// longer has a retained row, so drop it rather than invent one.
		if extraOut[i].y >= split+rows {
			extraOut[i].y = -1
			continue
		}
		extraOut[i].y -= dropped
		if extraOut[i].y < 0 {
			extraOut[i].y = -1
		}
	}
	s.scrollback.lines = append([]Line(nil), sb...)
	s.scrollback.start = 0

	visible := out[split:]
	if len(visible) > rows {
		visible = visible[:rows]
	}
	lines := make([]Line, rows)
	copy(lines, visible)
	for i := len(visible); i < rows; i++ {
		lines[i] = newLine(cols, blank)
	}
	s.primary.lines = lines
	s.primary.cols, s.primary.rows = cols, rows

	liveY, liveX = s.cursor.y, s.cursor.x
	if cursorLine >= 0 {
		liveY = min(max(cursorLine-split, 0), rows-1)
		liveX = min(max(cursorCol, 0), cols-1)
		// Never leave the cursor on the continuation half of a wide glyph.
		if cells := lines[liveY].Cells; liveX > 0 && liveX < len(cells) && cells[liveX].Width == 0 {
			liveX--
		}
	}

	savedY, savedX = saved.y, saved.x
	if savedAbs >= 0 && savedLine >= 0 {
		savedY = min(max(savedLine-split, 0), rows-1)
		savedX = min(max(savedCol, 0), cols-1)
		if cells := lines[savedY].Cells; savedX > 0 && savedX < len(cells) && cells[savedX].Width == 0 {
			savedX--
		}
	}
	// Release the source cell references but keep the line arrays for the next
	// resize.
	clear(all)
	s.reflowAll = all[:0]
	clear(out)
	s.reflowOut = out[:0]
	return liveY, liveX, savedY, savedX, extraOut
}

// trimReflowBlanks drops trailing unstyled blanks from a logical line. Colored
// blanks and blanks inside hyperlinks are content and are preserved.
func trimReflowBlanks(cells []Cell) []Cell {
	n := len(cells)
	for n > 0 && isReflowBlank(cells[n-1]) {
		n--
	}
	return cells[:n]
}

func isReflowBlank(c Cell) bool {
	return c.Width == 1 && c.Rune == ' ' && c.Cluster == 0 && c.Attr == 0 &&
		c.Underline == UnderlineNone && c.FG.Mode == ColorDefault &&
		c.BG.Mode == ColorDefault && c.UL.Mode == ColorDefault && c.Link == 0
}

// reflowPaddingOnly reports whether every cell in lines is default padding and
// none of them carries shell-integration metadata. Such rows can be dropped
// from the bottom of the viewport to keep a cursor visible without losing
// content.
func reflowPaddingOnly(lines []Line) bool {
	for _, line := range lines {
		if line.Prompt != 0 || line.ExitCode != -1 {
			return false
		}
		for _, c := range line.Cells {
			if !isReflowBlank(c) {
				return false
			}
		}
	}
	return true
}

// reflowCells packs a logical cell stream into rows of cols cells. Wide cells
// and their continuations stay together: when a wide cell does not fit at the
// end of a row it moves to the next one and the short row is padded.
//
// Each anchor's off is a source index; row and col receive the packed position
// of that cell (including any padding inserted before it). Anchors whose cell
// is not emitted (for example an orphan continuation) are left at row -1.
func reflowCells(src []Cell, cols int, blank Cell, anchors []reflowAnchor) (rows [][]Cell) {
	for i := range anchors {
		anchors[i].row, anchors[i].col = -1, -1
	}
	// The rows of one logical line share a single backing array. A full-screen
	// rewrap would otherwise allocate one cell slice per output row.
	perRow := cols
	if perRow > 1 {
		perRow--
	}
	maxRows := len(src)/max(perRow, 1) + 2
	backing := make([]Cell, maxRows*cols)
	rows = make([][]Cell, 0, maxRows)
	used := 0
	row := backing[0:0:cols]
	flush := func() {
		for len(row) < cols {
			row = append(row, blank)
		}
		rows = append(rows, row)
		used += cols
		if used+cols <= len(backing) {
			row = backing[used : used : used+cols]
		} else {
			row = make([]Cell, 0, cols)
		}
	}
	mark := func(i int) {
		for a := range anchors {
			if anchors[a].off == i {
				anchors[a].row, anchors[a].col = len(rows), len(row)
			}
		}
	}
	for i := 0; i < len(src); i++ {
		c := src[i]
		if c.Width == 0 {
			// Orphan continuation in the source; drop it rather than emit an
			// invalid cell at the start of a row.
			continue
		}
		w := int(c.Width)
		if w > 2 {
			w = 2
			c.Width = 2
		}
		if w > cols {
			// A wide glyph cannot fit a one-column row. Keep its base as a
			// single-width cell instead of dropping the character.
			w = 1
			c.Width = 1
		}
		if len(row)+w > cols {
			flush()
		}
		mark(i)
		row = append(row, c)
		if w == 2 {
			cont := Cell{Width: 0, BG: c.BG, Link: c.Link}
			if i+1 < len(src) && src[i+1].Width == 0 {
				i++
				cont = src[i]
			}
			mark(i)
			row = append(row, cont)
		}
	}
	if len(row) > 0 || len(rows) == 0 {
		flush()
	}
	return rows
}

func resizeCells(cells []Cell, cols int, blank Cell) []Cell {
	if len(cells) < cols {
		for len(cells) < cols {
			cells = append(cells, blank)
		}
		return cells
	}
	if len(cells) > cols {
		return cells[:cols]
	}
	return cells
}

// --- DEC graphics ---------------------------------------------------------

var decGraphics = [32]rune{
	' ', '◆', '▒', '␉', '␌', '␍', '␊', '°',
	'±', '␤', '␋', '┘', '┐', '┌', '└', '┼',
	'⎺', '⎻', '─', '⎼', '⎽', '├', '┤', '┴',
	'┬', '│', '≤', '≥', 'π', '≠', '£', '·',
}

// --- helpers used by tests and the renderer -------------------------------

// TextRange returns the text of row y from column from to to, exclusive.
func (s *Screen) TextRange(y, from, to int) string {
	cells := s.Row(y)
	if cells == nil {
		return ""
	}
	if from < 0 {
		from = 0
	}
	if to > len(cells) {
		to = len(cells)
	}
	if from >= to {
		return ""
	}
	out := make([]byte, 0, to-from)
	for _, c := range cells[from:to] {
		if c.Width == 0 {
			continue
		}
		out = append(out, s.CellText(c)...)
	}
	return string(out)
}
