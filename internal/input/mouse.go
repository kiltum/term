package input

import (
	"fmt"
	"unicode/utf8"

	"github.com/kiltum/term/vt"
)

// MouseButton identifies a mouse button or wheel direction.
type MouseButton uint8

// Mouse buttons and wheel directions.
const (
	MouseNone MouseButton = iota
	MouseLeft
	MouseMiddle
	MouseRight
	MouseWheelUp
	MouseWheelDown
	MouseWheelLeft
	MouseWheelRight
)

// MouseAction is the kind of mouse event.
type MouseAction uint8

// Mouse event actions.
const (
	MousePress MouseAction = iota
	MouseRelease
	MouseMotion
)

// MouseEvent is a cell-coordinate mouse event.
type MouseEvent struct {
	X, Y   int // zero-based cell coordinates
	Button MouseButton
	Action MouseAction
	Mods   Mods
}

// EncodeMouse encodes a mouse event according to the active reporting mode and
// encoding. It returns nil when the application has not requested mouse input
// or the mode does not report this event class.
func EncodeMouse(ev MouseEvent, modes vt.Modes) []byte {
	switch modes.MouseMode {
	case vt.MouseOff:
		return nil
	case vt.MouseX10:
		if ev.Action != MousePress {
			return nil
		}
	case vt.MouseVT200:
		if ev.Action == MouseMotion {
			return nil
		}
	case vt.MouseButtonEvent:
		if ev.Action == MouseMotion && ev.Button == MouseNone {
			return nil
		}
	case vt.MouseAnyEvent:
		// All events are reported.
	}

	code := mouseCode(ev)
	if ev.Action == MouseRelease && (modes.MouseEncoding == vt.MouseEncodingSGR || modes.MouseEncoding == vt.MouseEncodingSGRPixels) {
		// SGR identifies the released button and uses a lowercase final byte.
		code = mouseButtonCode(ev.Button) + mouseMods(ev.Mods)
	}
	x := ev.X + 1
	y := ev.Y + 1
	if x < 1 {
		x = 1
	}
	if y < 1 {
		y = 1
	}

	switch modes.MouseEncoding {
	case vt.MouseEncodingSGR, vt.MouseEncodingSGRPixels:
		final := byte('M')
		if ev.Action == MouseRelease {
			final = 'm'
		}
		return []byte(fmt.Sprintf("\x1b[<%d;%d;%d%c", code, x, y, final))

	case vt.MouseEncodingURXVT:
		return []byte(fmt.Sprintf("\x1b[%d;%d;%dM", code+32, x, y))

	case vt.MouseEncodingUTF8:
		out := []byte{0x1b, '[', 'M', byte(code + 32)}
		out = utf8.AppendRune(out, rune(x+32))
		out = utf8.AppendRune(out, rune(y+32))
		return out

	case vt.MouseEncodingX10:
		// The legacy byte protocol cannot express coordinates above 223; xterm
		// clamps instead of dropping the report.
		if x > 223 {
			x = 223
		}
		if y > 223 {
			y = 223
		}
		return []byte{0x1b, '[', 'M', byte(code + 32), byte(x + 32), byte(y + 32)}
	}
	return nil
}

func mouseCode(ev MouseEvent) int {
	mods := mouseMods(ev.Mods)
	if ev.Action == MouseMotion {
		base := 32
		if ev.Button == MouseNone {
			base += 3
		} else {
			base += mouseButtonCode(ev.Button)
		}
		return base + mods
	}
	if ev.Action == MouseRelease {
		// In legacy encodings release is button 3; SGR keeps the button and
		// uses the 'm' final byte, which is handled by EncodeMouse.
		if mouseIsWheel(ev.Button) {
			return mouseButtonCode(ev.Button) + mods
		}
		return 3 + mods
	}
	return mouseButtonCode(ev.Button) + mods
}

func mouseButtonCode(b MouseButton) int {
	switch b {
	case MouseLeft:
		return 0
	case MouseMiddle:
		return 1
	case MouseRight:
		return 2
	case MouseWheelUp:
		return 64
	case MouseWheelDown:
		return 65
	case MouseWheelLeft:
		return 66
	case MouseWheelRight:
		return 67
	case MouseNone:
		return 3
	}
	return 3
}

func mouseIsWheel(b MouseButton) bool {
	switch b {
	case MouseWheelUp, MouseWheelDown, MouseWheelLeft, MouseWheelRight:
		return true
	case MouseNone, MouseLeft, MouseMiddle, MouseRight:
		return false
	}
	return false
}

func mouseMods(m Mods) int {
	n := 0
	if m&Shift != 0 {
		n |= 4
	}
	if m&Alt != 0 {
		n |= 8
	}
	if m&Ctrl != 0 {
		n |= 16
	}
	return n
}
