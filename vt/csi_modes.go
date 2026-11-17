package vt

// defaultModes is the mode state of a fresh screen and the state both reset
// paths (RIS and DECSTR) restore. Keeping one literal means resetState and
// softReset cannot drift apart; softReset re-applies the mouse mode and
// encoding it deliberately preserves.
func defaultModes() Modes {
	return Modes{
		AutoWrap:           true,
		Autorepeat:         true,
		CursorVisible:      true,
		GraphemeClustering: true,
		MouseEncoding:      MouseEncodingX10,
	}
}

// csiBoolState maps a boolean mode to its DECRQM state.
func csiBoolState(on bool) ModeState {
	if on {
		return ModeSet
	}
	return ModeReset
}

// modeKey identifies one terminal mode. ANSI modes have private == false; DEC
// private modes (CSI ? Ps h/l) have private == true.
type modeKey struct {
	private bool
	id      int
}

// modeEntry is one row of modeTable, the single semantic description of a
// terminal mode. setMode, modeState, xtermSaveMode and xtermRestoreMode all
// consult it, so a mode can no longer be handled by one switch and forgotten
// by another.
//
//   - set applies a set or reset. nil means the mode is accepted with no
//     effect. Every special side effect (resizing, cursor movement, damage,
//     alt-screen switches, conformance gates) lives in this function.
//   - get reports the current state of a dynamic mode. It is nil for modes
//     whose state lives in the shared report-only store or that are fixed.
//   - fixed is a non-zero ModePermanentlySet/ModePermanentlyReset when the
//     mode always reports that state, whatever set does. Zero means dynamic.
//   - saveable says whether XTSAVE records the mode for XTRESTORE.
type modeEntry struct {
	name     string
	key      modeKey
	set      func(*Screen, bool)
	get      func(*Screen) bool
	fixed    ModeState
	saveable bool
}

// reportModeLimit is the size of the single store for modes that have no typed
// field in Modes. Every table entry that uses the store has an id below it.
const reportModeLimit = 128

// reportModes is the one store for modes that have no typed field: index 0 is
// ANSI, index 1 is DEC private. It replaces the former separately maintained
// extraModes and ansiModes arrays.
type reportModeStore [2][reportModeLimit]bool

func modeStoreIndex(private bool) int {
	if private {
		return 1
	}
	return 0
}

func (s *Screen) setReportMode(k modeKey, on bool) {
	if k.id < 0 || k.id >= reportModeLimit {
		return
	}
	s.reportModes[modeStoreIndex(k.private)][k.id] = on
}

func (s *Screen) reportModeState(k modeKey) bool {
	if k.id < 0 || k.id >= reportModeLimit {
		return false
	}
	return s.reportModes[modeStoreIndex(k.private)][k.id]
}

// boolMode builds an entry for a mode backed by one boolean field in Modes.
func boolMode(name string, k modeKey, field func(*Screen) *bool) modeEntry {
	return modeEntry{
		name:     name,
		key:      k,
		set:      func(s *Screen, on bool) { *field(s) = on },
		get:      func(s *Screen) bool { return *field(s) },
		saveable: true,
	}
}

// reportMode builds an entry for a mode that only needs the shared report-only
// store: it has no typed field and no side effect beyond being reported.
func reportMode(name string, k modeKey) modeEntry {
	return modeEntry{
		name:     name,
		key:      k,
		set:      func(s *Screen, on bool) { s.setReportMode(k, on) },
		saveable: true,
	}
}

// fixedMode builds an entry for a mode whose DECRQM state never changes. Its
// set behavior is accepted with no effect.
func fixedMode(name string, k modeKey) modeEntry {
	return modeEntry{name: name, key: k, fixed: ModePermanentlyReset, saveable: true}
}

// mouseMode builds an entry for one mouse reporting mode.
func mouseMode(name string, id int, m MouseMode) modeEntry {
	return modeEntry{
		name:     name,
		key:      modeKey{true, id},
		set:      func(s *Screen, on bool) { s.csiSetMouseMode(m, on) },
		get:      func(s *Screen) bool { return s.modes.MouseMode == m },
		saveable: true,
	}
}

// mouseEncodingMode builds an entry for one mouse report encoding.
func mouseEncodingMode(name string, id int, enc MouseEncoding) modeEntry {
	return modeEntry{
		name:     name,
		key:      modeKey{true, id},
		set:      func(s *Screen, on bool) { s.csiSetMouseEncoding(enc, on) },
		get:      func(s *Screen) bool { return s.modes.MouseEncoding == enc },
		saveable: true,
	}
}

// modeTable is the semantic source of truth for every ANSI and DEC private
// mode the core recognizes. Modes absent from the table are ignored (DECSET)
// and report ModeNotRecognized (DECRQM), as xterm does.
var modeTable = []modeEntry{
	// ANSI modes (CSI Ps h/l).
	reportMode("KAM", modeKey{false, 2}),
	boolMode("IRM", modeKey{false, 4}, func(s *Screen) *bool { return &s.modes.Insert }),
	reportMode("SRM", modeKey{false, 12}),
	boolMode("LNM", modeKey{false, 20}, func(s *Screen) *bool { return &s.modes.NewLineMode }),
	// ANSI modes xterm reports as permanently reset (see the esctest knownBug).
	fixedMode("ANSI1", modeKey{false, 1}),
	fixedMode("ANSI5", modeKey{false, 5}),
	fixedMode("ANSI7", modeKey{false, 7}),
	fixedMode("ANSI10", modeKey{false, 10}),
	fixedMode("ANSI11", modeKey{false, 11}),
	fixedMode("ANSI13", modeKey{false, 13}),
	fixedMode("ANSI14", modeKey{false, 14}),
	fixedMode("ANSI15", modeKey{false, 15}),
	fixedMode("ANSI16", modeKey{false, 16}),
	fixedMode("ANSI17", modeKey{false, 17}),
	fixedMode("ANSI18", modeKey{false, 18}),
	fixedMode("ANSI19", modeKey{false, 19}),

	// DEC private modes (CSI ? Ps h/l).
	boolMode("DECCKM", modeKey{true, 1}, func(s *Screen) *bool { return &s.modes.ApplicationCursor }),
	{
		name:     "DECCOLM",
		key:      modeKey{true, 3},
		set:      (*Screen).setDECCOLM,
		get:      func(s *Screen) bool { return s.cols == 132 },
		saveable: true,
	},
	reportMode("DEC4", modeKey{true, 4}),
	{
		name:     "DECSCNM",
		key:      modeKey{true, 5},
		set:      (*Screen).setReverseVideoMode,
		get:      func(s *Screen) bool { return s.modes.ReverseVideo },
		saveable: true,
	},
	{
		name:     "DECOM",
		key:      modeKey{true, 6},
		set:      (*Screen).setOriginMode,
		get:      func(s *Screen) bool { return s.modes.Origin },
		saveable: true,
	},
	boolMode("DECAWM", modeKey{true, 7}, func(s *Screen) *bool { return &s.modes.AutoWrap }),
	{
		// DECARM is accepted but xterm reports it permanently reset.
		name:     "DECARM",
		key:      modeKey{true, 8},
		set:      func(s *Screen, on bool) { s.modes.Autorepeat = on },
		fixed:    ModePermanentlyReset,
		saveable: true,
	},
	mouseMode("MOUSE-X10", 9, MouseX10),
	{
		name: "CURSOR-BLINK",
		key:  modeKey{true, 12},
		set: func(s *Screen, on bool) {
			s.modes.CursorBlink = on
			s.cursorBlinkSet = true
		},
		get:      func(s *Screen) bool { return s.modes.CursorBlink },
		saveable: true,
	},
	reportMode("DEC18", modeKey{true, 18}),
	reportMode("DEC19", modeKey{true, 19}),
	{
		name:     "DECTCEM",
		key:      modeKey{true, 25},
		set:      (*Screen).setCursorVisibleMode,
		get:      func(s *Screen) bool { return s.modes.CursorVisible },
		saveable: true,
	},
	reportMode("DEC34", modeKey{true, 34}),
	reportMode("DEC35", modeKey{true, 35}),
	reportMode("DEC36", modeKey{true, 36}),
	reportMode("ALLOW80TO132", modeKey{true, 40}),
	boolMode("MOREFIX", modeKey{true, 41}, func(s *Screen) *bool { return &s.modes.MoreFix }),
	reportMode("DEC42", modeKey{true, 42}),
	boolMode("REVERSE-WRAP", modeKey{true, 45}, func(s *Screen) *bool { return &s.modes.ReverseWrap }),
	{
		name:     "ALT47",
		key:      modeKey{true, 47},
		set:      (*Screen).setAltScreenOnly,
		get:      func(s *Screen) bool { return s.usingAlt },
		saveable: true,
	},
	reportMode("DEC57", modeKey{true, 57}),
	fixedMode("DEC60", modeKey{true, 60}),
	fixedMode("DEC61", modeKey{true, 61}),
	fixedMode("DEC64", modeKey{true, 64}),
	boolMode("DECNKM", modeKey{true, 66}, func(s *Screen) *bool { return &s.modes.ApplicationKeypad }),
	reportMode("DEC67", modeKey{true, 67}),
	fixedMode("DEC68", modeKey{true, 68}),
	{
		name:     "DECLRMM",
		key:      modeKey{true, 69},
		set:      (*Screen).setLeftRightMarginMode,
		get:      func(s *Screen) bool { return s.modes.LeftRightMargin },
		saveable: true,
	},
	fixedMode("DEC73", modeKey{true, 73}),
	fixedMode("DEC81", modeKey{true, 81}),
	{
		name:     "DECNCSM",
		key:      modeKey{true, 95},
		set:      (*Screen).setDECNCSM,
		saveable: true,
	},
	reportMode("DEC96", modeKey{true, 96}),
	reportMode("DEC97", modeKey{true, 97}),
	reportMode("DEC98", modeKey{true, 98}),
	reportMode("DEC99", modeKey{true, 99}),
	reportMode("DEC100", modeKey{true, 100}),
	reportMode("DEC101", modeKey{true, 101}),
	reportMode("DEC102", modeKey{true, 102}),
	reportMode("DEC103", modeKey{true, 103}),
	reportMode("DEC104", modeKey{true, 104}),
	reportMode("DEC106", modeKey{true, 106}),
	mouseMode("MOUSE1000", 1000, MouseVT200),
	mouseMode("MOUSE1002", 1002, MouseButtonEvent),
	mouseMode("MOUSE1003", 1003, MouseAnyEvent),
	boolMode("FOCUS1004", modeKey{true, 1004}, func(s *Screen) *bool { return &s.modes.FocusEvents }),
	mouseEncodingMode("MOUSE1005", 1005, MouseEncodingUTF8),
	mouseEncodingMode("MOUSE1006", 1006, MouseEncodingSGR),
	mouseEncodingMode("MOUSE1015", 1015, MouseEncodingURXVT),
	fixedMode("MOUSE1016", modeKey{true, 1016}),
	boolMode("META1034", modeKey{true, 1034}, func(s *Screen) *bool { return &s.modes.MetaSendsEscape }),
	boolMode("ALT1036", modeKey{true, 1036}, func(s *Screen) *bool { return &s.modes.AltSendsEscape }),
	boolMode("ALT1039", modeKey{true, 1039}, func(s *Screen) *bool { return &s.modes.AltSendsEscape }),
	{
		name:     "ALT1047",
		key:      modeKey{true, 1047},
		set:      (*Screen).setAltScreenClearOnExit,
		get:      func(s *Screen) bool { return s.usingAlt },
		saveable: true,
	},
	{
		// A one-shot cursor action: it always reports reset.
		name:     "1048",
		key:      modeKey{true, 1048},
		set:      (*Screen).setSavedCursorMode,
		fixed:    ModeReset,
		saveable: true,
	},
	{
		name:     "ALT1049",
		key:      modeKey{true, 1049},
		set:      (*Screen).setAltScreenWithCursor,
		get:      func(s *Screen) bool { return s.usingAlt },
		saveable: true,
	},
	boolMode("BRACKETPASTE", modeKey{true, 2004}, func(s *Screen) *bool { return &s.modes.BracketedPaste }),
	boolMode("SYNCOUT", modeKey{true, 2026}, func(s *Screen) *bool { return &s.modes.SynchronizedOutput }),
	boolMode("GRAPHEME", modeKey{true, 2027}, func(s *Screen) *bool { return &s.modes.GraphemeClustering }),
}

// modeIndex maps a mode key to its table entry. It is built once so set/report
// lookups stay O(1) without a per-operation switch.
var modeIndex = func() map[modeKey]*modeEntry {
	m := make(map[modeKey]*modeEntry, len(modeTable))
	for i := range modeTable {
		m[modeTable[i].key] = &modeTable[i]
	}
	return m
}()

// lookupMode returns the table entry for a mode, or nil when the mode is not
// recognized.
func lookupMode(private bool, id int) *modeEntry {
	return modeIndex[modeKey{private, id}]
}

// setMode applies one ANSI or DEC private mode change. Unknown modes are
// ignored; every side effect comes from the table entry's set function.
func (s *Screen) setMode(private bool, mode int, on bool) {
	e := lookupMode(private, mode)
	if e == nil || e.set == nil {
		return
	}
	e.set(s, on)
}

// modeState reports the DECRQM state of a mode.
func (s *Screen) modeState(private bool, mode int) ModeState {
	e := lookupMode(private, mode)
	if e == nil {
		return ModeNotRecognized
	}
	if e.fixed != 0 {
		return e.fixed
	}
	if e.get != nil {
		return csiBoolState(e.get(s))
	}
	return csiBoolState(s.reportModeState(e.key))
}

// xtermSaveMode records the current state of a DEC private mode for a later
// XTRESTORE (CSI ? Pm s). Unknown or non-saveable modes are not recorded.
func (s *Screen) xtermSaveMode(mode int) {
	e := lookupMode(true, mode)
	if e == nil || !e.saveable {
		return
	}
	var value bool
	switch s.modeState(true, mode) {
	case ModeSet, ModePermanentlySet:
		value = true
	case ModeReset, ModePermanentlyReset:
		value = false
	case ModeNotRecognized:
		return
	}
	if s.savedModes == nil {
		s.savedModes = make(map[int]bool, 8)
	}
	s.savedModes[mode] = value
}

// xtermRestoreMode reapplies a mode value saved by XTSAVE.
func (s *Screen) xtermRestoreMode(mode int) {
	value, ok := s.savedModes[mode]
	if !ok {
		return
	}
	s.setMode(true, mode, value)
}

// --- set functions with side effects --------------------------------------

// setDECCOLM implements the 80/132-column mode. Mode 40 (Allow80To132) gates
// it and DECNCSM (95) keeps the screen contents.
func (s *Screen) setDECCOLM(on bool) {
	if !s.reportModeState(modeKey{true, 40}) { // Allow80To132 is off
		return
	}
	width := 80
	if on {
		width = 132
	}
	if s.cols != width {
		s.Resize(width, s.rows)
	}
	if !s.reportModeState(modeKey{true, 95}) { // DECNCSM: keep screen contents
		s.eraseDisplay(2)
		// DECCOLM without DECNCSM clears the document. Keep
		// ScrollbackTotal monotonic for selections and image anchors, but
		// drop every image because the cells it covered are gone.
		s.clearImages()
		s.emitImageDeleteAll()
		s.scrollback.clearRetained()
	}
	s.resetMargins()
	s.cursorHome()
	s.setReportMode(modeKey{true, 3}, s.cols == 132)
}

// setDECNCSM implements DECNCSM, which exists only at VT500 and later.
func (s *Screen) setDECNCSM(on bool) {
	if s.conformanceLevel >= 5 {
		s.setReportMode(modeKey{true, 95}, on)
	}
}

func (s *Screen) setReverseVideoMode(on bool) {
	s.modes.ReverseVideo = on
	// The whole screen changes presentation, so repaint it.
	s.markAllDirty()
}

func (s *Screen) setOriginMode(on bool) {
	s.modes.Origin = on
	s.cursorHome()
}

func (s *Screen) setCursorVisibleMode(on bool) {
	s.modes.CursorVisible = on
	s.markRow(s.cursor.y)
}

func (s *Screen) setLeftRightMarginMode(on bool) {
	if s.conformanceLevel < 4 {
		return
	}
	s.modes.LeftRightMargin = on
	if !on {
		s.resetMargins()
	}
}

func (s *Screen) setAltScreenOnly(on bool) {
	s.setAltScreen(on)
}

func (s *Screen) setAltScreenClearOnExit(on bool) {
	if on {
		s.setAltScreen(true)
		return
	}
	s.clearAltScreen()
	s.setAltScreen(false)
}

func (s *Screen) setSavedCursorMode(on bool) {
	if on {
		s.saveCursor()
	} else {
		s.restoreCursor()
	}
}

func (s *Screen) setAltScreenWithCursor(on bool) {
	if on {
		s.saveCursor()
		s.clearAltScreen()
		s.setAltScreen(true)
		return
	}
	s.setAltScreen(false)
	s.restoreCursor()
}

// csiSetMouseMode enables a mouse reporting mode, or disables it only when it
// is the active one.
func (s *Screen) csiSetMouseMode(m MouseMode, on bool) {
	if on {
		s.modes.MouseMode = m
		return
	}
	if s.modes.MouseMode == m {
		s.modes.MouseMode = MouseOff
	}
}

// csiSetMouseEncoding enables a mouse encoding, or disables it only when it is
// the active one, falling back to X10.
func (s *Screen) csiSetMouseEncoding(enc MouseEncoding, on bool) {
	if on {
		s.modes.MouseEncoding = enc
		return
	}
	if s.modes.MouseEncoding == enc {
		s.modes.MouseEncoding = MouseEncodingX10
	}
}
