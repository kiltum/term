package vt

// CursorStyle is the shape requested by DECSCUSR.
type CursorStyle uint8

// Cursor styles.
const (
	CursorBlock CursorStyle = iota
	CursorUnderline
	CursorBar
)

// Cursor describes where and how the cursor is drawn.
type Cursor struct {
	X, Y    int
	Visible bool
	Style   CursorStyle
	Blink   bool
}

// MouseMode is the active mouse reporting mode.
type MouseMode uint8

// Mouse reporting modes.
const (
	MouseOff MouseMode = iota
	MouseX10
	MouseVT200
	MouseButtonEvent
	MouseAnyEvent
)

// MouseEncoding is the wire encoding used for mouse reports.
type MouseEncoding uint8

// Mouse report encodings.
const (
	MouseEncodingX10 MouseEncoding = iota
	MouseEncodingUTF8
	MouseEncodingSGR
	MouseEncodingURXVT
	MouseEncodingSGRPixels
)

// Modes holds every mode the core tracks. The input layer and renderer read it
// through Screen.Modes; the core updates it from DECSET/DECRST.
type Modes struct {
	ApplicationCursor  bool
	ApplicationKeypad  bool
	ReverseVideo       bool
	Origin             bool
	AutoWrap           bool
	Autorepeat         bool
	CursorVisible      bool
	CursorBlink        bool
	Insert             bool
	NewLineMode        bool
	AlternateScreen    bool
	BracketedPaste     bool
	FocusEvents        bool
	SynchronizedOutput bool
	GraphemeClustering bool
	LeftRightMargin    bool
	MetaSendsEscape    bool
	AltSendsEscape     bool
	ReverseWrap        bool
	MoreFix            bool

	MouseMode     MouseMode
	MouseEncoding MouseEncoding

	// ModifyOtherKeys is the level set by CSI > 4 ; Ps m.
	ModifyOtherKeys int
	// KittyKeyboardFlags is the current kitty keyboard protocol flag set.
	KittyKeyboardFlags int
}

// ModeState is the DECRQM state value.
type ModeState uint8

// DECRQM reportable mode states.
const (
	ModeNotRecognized    ModeState = 0
	ModeSet              ModeState = 1
	ModeReset            ModeState = 2
	ModePermanentlySet   ModeState = 3
	ModePermanentlyReset ModeState = 4
)
