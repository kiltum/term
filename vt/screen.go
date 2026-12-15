package vt

import (
	"fmt"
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
	// rectScratch is reused by DECCRA so repeated block copies do not churn
	// large per-sequence allocations.
	rectScratch []Cell

	scrollback scrollback

	cursor cursorState
	// Each screen has its own saved cursor state (DECSC/DECRC; xterm
	// SaveRestoreCursor_AltVsMain).
	savedMain   savedState
	savedAlt    savedState
	cursorStyle CursorStyle
	// defaultCursorStyle/defaultCursorBlink are the client baseline restored by
	// RIS/DECSTR and used for DECRQSS while no application override is set.
	defaultCursorStyle CursorStyle
	defaultCursorBlink bool

	pen   Pen
	modes Modes

	// reportModes is the single store for modes that have no typed field in
	// Modes (see modeTable). It replaces the former extraModes/ansiModes pair.
	reportModes reportModeStore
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
	// paletteSet/default*Set/cursorStyleSet record application overrides for
	// M6 clients. They distinguish "explicitly set by OSC/DECSCUSR" from the
	// client's base theme, which the core does not own.
	paletteSet       [256]bool
	defaultFGSet     bool
	defaultBGSet     bool
	defaultCursorSet bool
	cursorStyleSet   bool
	cursorBlinkSet   bool
	special          [16]Color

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
	// clusterBuf is scratch for building cluster candidates without one heap
	// allocation per combining mark (the no-per-cell-allocation invariant).
	clusterBuf []byte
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

	// program holds OSC 7501 records keyed by record id. The zero value is an
	// empty set; programSeq stamps least-recently-updated eviction.
	program      map[string]programRecord
	programSeq   uint64
	programDirty bool

	lastPrinted rune
	lastCluster string

	cellW, cellH int
	kittyStack   []int

	// Scratch buffers reused by scrolling, damage extraction and reflow. They
	// are owned by the screen and never returned to callers except through the
	// documented TakeDamage lifetime.
	linePool      []Line
	damageRows    []int
	reflowAll     []Line
	reflowOut     []Line
	reflowAnchors []reflowAnchor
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
	s.paletteSet[i] = false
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

// ColorOverrides is the application-set color state. Unset fields inherit a
// client's base theme; the Has flags and PaletteSet entries are authoritative.
type ColorOverrides struct {
	FG, BG, Cursor          Color
	HasFG, HasBG, HasCursor bool
	Palette                 Palette
	PaletteSet              [256]bool
}

// DefaultColors returns the current default foreground, background and cursor
// colors (OSC 10/11/12).
func (s *Screen) DefaultColors() (fg, bg, cursor Color) {
	return s.defaultFG, s.defaultBG, s.defaultCursor
}

// ColorOverrides returns the application-set default colors and palette
// entries. Values not set by the application are marked unset so a client can
// resolve them from its own theme.
func (s *Screen) ColorOverrides() ColorOverrides {
	return ColorOverrides{
		FG:         s.defaultFG,
		BG:         s.defaultBG,
		Cursor:     s.defaultCursor,
		HasFG:      s.defaultFGSet,
		HasBG:      s.defaultBGSet,
		HasCursor:  s.defaultCursorSet,
		Palette:    s.palette,
		PaletteSet: s.paletteSet,
	}
}

// CursorOverrides reports application-set cursor style and blink separately.
// Unset fields inherit the client's configured defaults.
type CursorOverrides struct {
	Style    CursorStyle
	HasStyle bool
	Blink    bool
	HasBlink bool
}

// CursorOverrides returns the application-set cursor style/blink state.
func (s *Screen) CursorOverrides() CursorOverrides {
	return CursorOverrides{
		Style:    s.cursorStyle,
		HasStyle: s.cursorStyleSet,
		Blink:    s.modes.CursorBlink,
		HasBlink: s.cursorBlinkSet,
	}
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
	s.cursorStyleSet = false
	s.cursorBlinkSet = false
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
	s.defaultFGSet = false
	s.defaultBGSet = false
	s.defaultCursorSet = false
	s.fullDirty = true
}

// SetQueryBaseline replaces the base colours, palette and cursor defaults used
// to answer terminal queries. Entries the application set explicitly are kept;
// everything else falls back to this client baseline, and RIS/DECSTR restore
// it. It changes no rendered cell and is not an application override.
func (s *Screen) SetQueryBaseline(fg, bg, cursor Color, palette Palette, style CursorStyle, blink bool) {
	s.initialFG, s.initialBG, s.initialCursor = fg, bg, cursor
	s.configuredPalette = palette
	s.paletteConfigured = true
	s.colorsConfigured = true
	s.defaultCursorStyle = style
	s.defaultCursorBlink = blink
	if !s.defaultFGSet {
		s.defaultFG = fg
	}
	if !s.defaultBGSet {
		s.defaultBG = bg
	}
	if !s.defaultCursorSet {
		s.defaultCursor = cursor
	}
	for i := range palette {
		if !s.paletteSet[i] {
			s.palette[i] = palette[i]
		}
	}
	if !s.cursorStyleSet {
		s.cursorStyle = style
	}
	if !s.cursorBlinkSet {
		s.modes.CursorBlink = blink
	}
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
	s.paletteSet = [256]bool{}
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
	s.paletteSet[i] = false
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
	s.modes = defaultModes()
	s.resetCommon()
	s.cursor = cursorState{}
	s.titleSetHex = false
	s.titleQueryHex = false
	s.conformanceLevel = 5
	s.sclControls = 0
	s.linesPerPage = s.rows
	s.linesPerScreen = s.rows
	s.iconified = false
	s.winX, s.winY = 0, 0
	s.savedCols, s.savedRows = 0, 0
	s.fullscreen = false
	s.titleStack = s.titleStack[:0]
	s.parser.reset()
	s.utf8n = 0
}

// resetCommon clears the state that both a full reset (RIS) and a soft reset
// (DECSTR) restore to defaults. Both callers set s.modes before calling it;
// softReset then re-applies the mouse mode and encoding it preserves. Keeping
// this in one place means the two resets cannot disagree about rendition,
// margins, charsets, tab stops, the saved cursor, protection or the pending
// print state.
func (s *Screen) resetCommon() {
	s.pen.Reset()
	s.top, s.bottom = 0, s.rows-1
	s.left, s.right = 0, s.cols-1
	s.cursorStyle = s.defaultCursorStyle
	s.modes.CursorBlink = s.defaultCursorBlink
	s.cursorStyleSet = false
	s.cursorBlinkSet = false
	s.cursor.pendingWrap = false
	s.pending.valid = false
	// Both resets end any logical line a previous NEL left the cursor on, so a
	// following backspace must be allowed to reverse-wrap normally.
	s.suppressRevWrap = false
	s.placeholder = placeholderState{}
	s.currentLink = 0
	// DECSTR resets G0-G3 and the active set to their defaults (see the
	// DECSTRTests docstring in esctest2).
	s.charsets = [4]byte{'B', 'B', 'B', 'B'}
	s.charset = 0
	s.resetTabs()
	s.reportModes = reportModeStore{}
	s.savedModes = nil
	// DECSTR resets the saved cursor to home without moving the cursor
	// (SaveRestoreCursor_Reset).
	s.savedMain = savedState{}
	s.savedAlt = savedState{}
	s.sixelPalette = defaultSixelPalette()
	// DECSTR selects the main display (DECSASD) and the normal status-line
	// state, and resets the DECSACE extent used by rectangle checksums.
	s.statusDisplay = 0
	s.statusLineType = 0
	s.attrChangeExtent = 0
	// The kitty keyboard flags are reset with the modes, so the push stack that
	// would restore older flags must be cleared with them.
	s.kittyStack = s.kittyStack[:0]
	// REP must not repeat a character from before the reset.
	s.lastPrinted = 0
	s.lastCluster = ""
}

func (s *Screen) reset() {
	// DECCOLM's 132-column mode is a screen width, so a full reset returns
	// to the default 80 columns (RIS_ResetDECCOLM).
	if s.reportModeState(modeKey{true, 3}) && s.cols != 80 {
		s.cols = 80
	}
	s.scrollback.clear()
	// A full reset drops application palette changes but keeps the palette the
	// theme configured (or the built-in xterm palette when none was supplied).
	s.palette = s.ConfiguredPalette()
	for i := range s.special {
		s.special[i] = RGBColor(0xff, 0xff, 0xff)
	}
	s.paletteSet = [256]bool{}
	s.defaultFG = RGBColor(0xe5, 0xe5, 0xe5)
	s.defaultBG = RGBColor(0x1a, 0x1a, 0x1a)
	s.defaultCursor = RGBColor(0xe5, 0xe5, 0xe5)
	s.defaultFGSet = false
	s.defaultBGSet = false
	s.defaultCursorSet = false
	if !s.colorsConfigured {
		s.initialFG, s.initialBG, s.initialCursor = s.defaultFG, s.defaultBG, s.defaultCursor
	} else {
		s.defaultFG, s.defaultBG, s.defaultCursor = s.initialFG, s.initialBG, s.initialCursor
	}
	s.title, s.iconTitle, s.cwd = "", "", ""
	s.resetProgramStatus()
	s.usingAlt = false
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
	// DECSTR resets every mode to its initial value but deliberately preserves
	// mouse reporting mode and encoding: xterm's soft reset does not disable
	// mouse tracking, so an application that ignores the reset keeps working.
	mouse := s.modes.MouseMode
	enc := s.modes.MouseEncoding
	s.modes = defaultModes()
	s.modes.MouseMode = mouse
	s.modes.MouseEncoding = enc
	s.resetCommon()
	s.markAllDirty()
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
	// Clear in place: repeated enter/leave cycles must not reallocate the
	// backing grid and copy the cell storage each time.
	blank := s.eraseCell()
	if s.alt.cols != s.cols || s.alt.rows != s.rows {
		s.alt = newGrid(s.cols, s.rows, blank)
	} else {
		for i := range s.alt.lines {
			s.alt.lines[i] = resetLine(s.alt.lines[i].Cells, s.cols, blank)
		}
	}
	s.markAllDirty()
}

// --- resize ---------------------------------------------------------------

// Resize changes the visible grid. A width change reflows the primary screen
// and its scrollback: soft-wrapped runs (lines joined by Line.Wrapped) become
// logical lines that are rewrapped at the new width. An unwrapped line that
// still fits is padded or truncated; one with content beyond the new width is
// wrapped instead of cut, so widening restores it. A height-only change keeps
// the old truncate/pad behavior because the wraps cannot change.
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
