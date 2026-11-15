// Package input encodes keyboard input for the terminal's current modes.
//
// It is deliberately independent of the UI toolkit so the encoding can be
// tested without a window.
package input

import (
	"fmt"

	"github.com/kiltum/term/vt"
)

// Key is a non-text keyboard key, or KeyRune for a printable character.
type Key uint8

// Key values.
const (
	KeyNone Key = iota
	KeyRune
	KeyEnter
	KeyTab
	KeyBackspace
	KeyEscape
	KeyDelete
	KeyInsert
	KeyHome
	KeyEnd
	KeyPageUp
	KeyPageDown
	KeyUp
	KeyDown
	KeyLeft
	KeyRight
	KeyF1
	KeyF2
	KeyF3
	KeyF4
	KeyF5
	KeyF6
	KeyF7
	KeyF8
	KeyF9
	KeyF10
	KeyF11
	KeyF12
)

// Mods is a set of modifier keys.
type Mods uint8

// Modifier bits.
const (
	Ctrl Mods = 1 << iota
	Alt
	Shift
	Super
)

// Encode returns the bytes to send to the PTY for a key event. Printable text
// without Ctrl/Alt is expected to arrive through the text-input path, so Encode
// returns nil for it (see EncodeText).
func Encode(k Key, r rune, mods Mods, modes vt.Modes) []byte {
	if mods&Super != 0 {
		return nil
	}

	switch k {
	case KeyNone:
		return nil
	case KeyRune:
		return encodeRune(r, mods)
	case KeyEnter:
		if mods&Alt != 0 {
			return []byte{0x1b, '\r'}
		}
		return []byte{'\r'}
	case KeyTab:
		switch {
		case mods&Shift != 0:
			return []byte("\x1b[Z")
		case mods&Alt != 0:
			return []byte{0x1b, '\t'}
		default:
			return []byte{'\t'}
		}
	case KeyBackspace:
		switch {
		case mods&Ctrl != 0:
			return []byte{0x08}
		case mods&Alt != 0:
			return []byte{0x1b, 0x7f}
		default:
			return []byte{0x7f}
		}
	case KeyEscape:
		return []byte{0x1b}
	case KeyUp:
		return cursorKey('A', mods, modes.ApplicationCursor)
	case KeyDown:
		return cursorKey('B', mods, modes.ApplicationCursor)
	case KeyRight:
		return cursorKey('C', mods, modes.ApplicationCursor)
	case KeyLeft:
		return cursorKey('D', mods, modes.ApplicationCursor)
	case KeyHome:
		return funcKey('H', mods)
	case KeyEnd:
		return funcKey('F', mods)
	case KeyInsert:
		return tildeKey(2, mods)
	case KeyDelete:
		return tildeKey(3, mods)
	case KeyPageUp:
		return tildeKey(5, mods)
	case KeyPageDown:
		return tildeKey(6, mods)
	case KeyF1:
		return fKey('P', mods)
	case KeyF2:
		return fKey('Q', mods)
	case KeyF3:
		return fKey('R', mods)
	case KeyF4:
		return fKey('S', mods)
	case KeyF5:
		return tildeKey(15, mods)
	case KeyF6:
		return tildeKey(17, mods)
	case KeyF7:
		return tildeKey(18, mods)
	case KeyF8:
		return tildeKey(19, mods)
	case KeyF9:
		return tildeKey(20, mods)
	case KeyF10:
		return tildeKey(21, mods)
	case KeyF11:
		return tildeKey(23, mods)
	case KeyF12:
		return tildeKey(24, mods)
	}
	return nil
}

// EncodeText returns committed text input (typing, IME commit, paste source).
func EncodeText(text string) []byte { return []byte(text) }

// EncodePaste wraps text in bracketed-paste markers when the application has
// enabled them.
func EncodePaste(text string, bracketed bool) []byte {
	if !bracketed {
		return []byte(text)
	}
	out := make([]byte, 0, len(text)+12)
	out = append(out, "\x1b[200~"...)
	out = append(out, text...)
	out = append(out, "\x1b[201~"...)
	return out
}

func encodeRune(r rune, mods Mods) []byte {
	if r == 0 {
		return nil
	}
	if mods&Ctrl != 0 {
		c, ok := controlByte(r)
		if !ok {
			return nil
		}
		if mods&Alt != 0 {
			return []byte{0x1b, c}
		}
		return []byte{c}
	}
	if mods&Alt != 0 {
		return append([]byte{0x1b}, []byte(string(r))...)
	}
	return nil
}

// controlByte maps Ctrl+<key> to its C0 byte.
func controlByte(r rune) (byte, bool) {
	switch {
	case r >= 'a' && r <= 'z':
		return byte(r-'a') + 1, true
	case r >= 'A' && r <= 'Z':
		return byte(r-'A') + 1, true
	}
	switch r {
	case ' ', '@', '2':
		return 0x00, true
	case '[', '3':
		return 0x1b, true
	case '\\', '4':
		return 0x1c, true
	case ']', '5':
		return 0x1d, true
	case '^', '6':
		return 0x1e, true
	case '_', '7':
		return 0x1f, true
	case '?', '8':
		return 0x7f, true
	}
	return 0, false
}

func cursorKey(final byte, mods Mods, appCursor bool) []byte {
	if mp := modParam(mods); mp != 1 {
		return []byte(fmt.Sprintf("\x1b[1;%d%c", mp, final))
	}
	if appCursor {
		return []byte{0x1b, 'O', final}
	}
	return []byte{0x1b, '[', final}
}

func funcKey(final byte, mods Mods) []byte {
	if mp := modParam(mods); mp != 1 {
		return []byte(fmt.Sprintf("\x1b[1;%d%c", mp, final))
	}
	return []byte{0x1b, '[', final}
}

func tildeKey(code int, mods Mods) []byte {
	if mp := modParam(mods); mp != 1 {
		return []byte(fmt.Sprintf("\x1b[%d;%d~", code, mp))
	}
	return []byte(fmt.Sprintf("\x1b[%d~", code))
}

func fKey(ss3 byte, mods Mods) []byte {
	if mp := modParam(mods); mp != 1 {
		return []byte(fmt.Sprintf("\x1b[1;%d%c", mp, ss3))
	}
	return []byte{0x1b, 'O', ss3}
}

// modParam is the xterm modifier parameter: 1 + shift + 2*alt + 4*ctrl.
func modParam(mods Mods) int {
	n := 1
	if mods&Shift != 0 {
		n++
	}
	if mods&Alt != 0 {
		n += 2
	}
	if mods&Ctrl != 0 {
		n += 4
	}
	return n
}
