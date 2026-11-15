package vt

// Attr is a bitset of character attributes.
type Attr uint16

// Character attribute bits.
const (
	AttrBold Attr = 1 << iota
	AttrFaint
	AttrItalic
	AttrUnderline
	AttrBlink
	AttrReverse
	AttrConceal
	AttrStrike
	AttrOverline
	// AttrProtected marks a cell inside a SPA/EPA protected area. It has no
	// visual effect but blocks erasure.
	AttrProtected
	// AttrDecProtected marks a cell protected by DECSCA. Only selective
	// erase operations (DECSED, DECSEL, DECSERA) honour it.
	AttrDecProtected
)

// UnderlineStyle is the decoration used when AttrUnderline is set.
type UnderlineStyle uint8

// Underline styles.
const (
	UnderlineNone UnderlineStyle = iota
	UnderlineSingle
	UnderlineDouble
	UnderlineCurly
	UnderlineDotted
	UnderlineDashed
)

// Pen is the current drawing state applied to printed cells.
type Pen struct {
	Attr      Attr
	Underline UnderlineStyle
	FG        Color
	BG        Color
	UL        Color
}

// Reset returns the pen to its default state.
func (p *Pen) Reset() { *p = Pen{} }
