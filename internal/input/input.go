// Package input encodes keyboard input for the terminal's current modes.
//
// It is deliberately independent of the UI toolkit so the encoding can be
// tested without a window.
package input

import (
	"fmt"
	"strconv"
	"unicode"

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

// EventType is the kind of a key event, as reported by the kitty keyboard
// protocol when its event-type flag is set.
type EventType uint8

// Key event types.
const (
	Press EventType = iota
	Repeat
	Release
)

// Kitty keyboard protocol progressive-enhancement flags. They mirror the
// protocol's bit values and are validated by the core (vt.Modes).
const (
	// KittyDisambiguate reports Esc, modified printable keys and non-text
	// functional keys in the CSI u grammar instead of legacy sequences.
	KittyDisambiguate = 1 << 0
	// KittyReportEventTypes adds the press/repeat/release sub-parameter.
	KittyReportEventTypes = 1 << 1
	// KittyReportAlternateKeys adds the shifted and base-layout key codes.
	KittyReportAlternateKeys = 1 << 2
	// KittyReportAllKeys reports every key, including plain text, as an
	// escape code and suppresses the text encoding.
	KittyReportAllKeys = 1 << 3
	// KittyReportText adds the associated-text code points to key presses.
	// It is an enhancement to KittyReportAllKeys.
	KittyReportText = 1 << 4
)

// Event is one key event. Key, Rune, Mods and Type are what every encoding
// needs; the remaining fields carry information only the kitty keyboard
// protocol can report.
type Event struct {
	// Key is the key identifier, and Rune is the character the key produces
	// for KeyRune (the shifted form, when Shift is held).
	Key  Key
	Rune rune
	Mods Mods
	// Type distinguishes press, repeat and release. The zero value is Press,
	// so a caller that does not track releases need not set it.
	Type EventType
	// Shifted is the shifted form of the key when it differs from Rune, and
	// Base is the key at the same physical position in the standard PC-101
	// layout. They are reported only when the application asked for alternate
	// keys (flag 4); a zero value means "not known".
	Shifted rune
	Base    rune
	// Text is the text the key press inserts. It may differ from Rune for a
	// composed or input-method character and is reported only when the
	// application asked for associated text (flag 16).
	Text string
}

// Encode returns the bytes to send to the PTY for a key press. Printable text
// without Ctrl/Alt is expected to arrive through the text-input path, so Encode
// returns nil for it (see EncodeText). Encode is EncodeEvent for a plain press.
func Encode(k Key, r rune, mods Mods, modes vt.Modes) []byte {
	return EncodeEvent(Event{Key: k, Rune: r, Mods: mods}, modes)
}

// EncodeEvent returns the bytes to send to the PTY for one key event, honoring
// the kitty keyboard protocol and xterm's modifyOtherKeys before falling back
// to the legacy xterm encoding.
//
// The kitty encoding wins when the application enabled it, because it carries
// strictly more information (event type, alternate keys, associated text).
// modifyOtherKeys applies to the keys its name describes: printable characters
// and Enter/Tab/Escape/Backspace. Cursor, editing-keypad and function keys
// already carry a modifier parameter in the legacy encoding, so they keep it.
func EncodeEvent(ev Event, modes vt.Modes) []byte {
	// Super is reserved for window-manager and application shortcuts. The UI
	// consumes those; nothing here ever reaches the child.
	if ev.Mods&Super != 0 {
		return nil
	}

	if modes.KittyKeyboardFlags != 0 {
		if out := encodeKitty(ev, modes); out != nil {
			return out
		}
		// A key kitty chose not to encode (plain text under the disambiguate
		// flag only) keeps the legacy path below.
	}

	// Neither legacy encoding has a release event, and a repeat is another
	// press.
	switch ev.Type {
	case Press:
	case Release:
		return nil
	case Repeat:
		ev.Type = Press
	}

	if modes.ModifyOtherKeys > 0 && ev.Type == Press {
		if out := encodeModifyOtherKeys(ev, modes.ModifyOtherKeys); out != nil {
			return out
		}
	}

	return encodeLegacy(ev.Key, ev.Rune, ev.Mods, modes.ApplicationCursor)
}

// encodeLegacy is the xterm encoding used when neither negotiated protocol
// applies. It is unchanged from the pre-protocol implementation.
func encodeLegacy(k Key, r rune, mods Mods, appCursor bool) []byte {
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
		return cursorKey('A', mods, appCursor)
	case KeyDown:
		return cursorKey('B', mods, appCursor)
	case KeyRight:
		return cursorKey('C', mods, appCursor)
	case KeyLeft:
		return cursorKey('D', mods, appCursor)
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

// encodeKitty renders one key event in the kitty keyboard protocol's CSI u
// grammar. It returns nil when the event should use another encoding:
//
//   - the application set neither the disambiguate nor the report-all-keys
//     flag, so no key event is reported in the CSI u grammar;
//   - the event is a release or repeat the application did not ask for;
//   - the key produces text and the application did not ask for every key.
//     Plain and Shift-only printable keys stay on the text path, and Enter,
//     Tab and Backspace keep their legacy bytes when unmodified, so a shell
//     remains usable if a program crashes without resetting the flags.
//
// Functional keys always use the legacy final byte, with the kitty modifier
// parameter, because the protocol spells them as CSI 1;mods A (or the tilde
// form) rather than CSI 55352u.
func encodeKitty(ev Event, modes vt.Modes) []byte {
	flags := modes.KittyKeyboardFlags
	all := flags&KittyReportAllKeys != 0
	if !all && flags&KittyDisambiguate == 0 {
		return nil
	}
	// Only the event-type flag makes releases reportable. Without it a repeat
	// is reported as a press, which is the legacy behavior.
	if ev.Type == Release && flags&KittyReportEventTypes == 0 {
		return nil
	}

	if !all {
		if ev.Key == KeyEnter || ev.Key == KeyTab || ev.Key == KeyBackspace {
			// Unmodified, these stay legacy bytes and have no release or
			// repeat events.
			if ev.Type != Press || ev.Mods == 0 {
				return nil
			}
		}
		// Shift is part of the text, so Shift-only input is text and has no
		// key event to report.
		if ev.Key == KeyRune && ev.Mods&^Shift == 0 {
			return nil
		}
	}

	code, final, ok := kittyCode(ev)
	if !ok {
		return nil
	}

	mods := kittyModParam(ev.Mods)
	event := 0
	if flags&KittyReportEventTypes != 0 {
		switch ev.Type {
		case Press:
		case Repeat:
			event = 2
		case Release:
			event = 3
		}
	}
	needEvent := event != 0
	needMods := mods != 1 || needEvent

	var text []byte
	if all && flags&KittyReportText != 0 && ev.Type == Press {
		text = kittyText(ev)
	}

	out := make([]byte, 0, 24)
	out = append(out, 0x1b, '[')
	// The legacy-final form is CSI 1;mods A; with neither a modifier nor an
	// event type nor text, the leading 1 is omitted entirely.
	if final == 'u' || code != 1 || needMods || len(text) > 0 {
		out = strconv.AppendInt(out, int64(code), 10)
	}

	if flags&KittyReportAlternateKeys != 0 && final == 'u' {
		shifted, base := 0, 0
		if ev.Mods&Shift != 0 {
			if ev.Shifted != 0 {
				shifted = int(ev.Shifted)
			} else if ev.Rune != 0 && ev.Rune != rune(code) {
				shifted = int(ev.Rune)
			}
			if shifted == code {
				shifted = 0
			}
		}
		if ev.Base != 0 && int(ev.Base) != code {
			base = int(ev.Base)
		}
		if shifted != 0 {
			out = append(out, ':')
			out = strconv.AppendInt(out, int64(shifted), 10)
		}
		if base != 0 {
			if shifted == 0 {
				out = append(out, ':')
			}
			out = append(out, ':')
			out = strconv.AppendInt(out, int64(base), 10)
		}
	}

	if needMods || len(text) > 0 {
		out = append(out, ';')
	}
	if needMods {
		out = strconv.AppendInt(out, int64(mods), 10)
		if needEvent {
			out = append(out, ':')
			out = strconv.AppendInt(out, int64(event), 10)
		}
	}
	if len(text) > 0 {
		out = append(out, ';')
		out = append(out, text...)
	}
	out = append(out, final)
	return out
}

// kittyCode maps a key to the number and final byte of the CSI u grammar.
func kittyCode(ev Event) (code int, final byte, ok bool) {
	switch ev.Key {
	case KeyNone:
		return 0, 0, false
	case KeyRune:
		if ev.Rune == 0 {
			return 0, 0, false
		}
		// The protocol always numbers a character key by its unshifted form:
		// Ctrl+Shift+a is CSI 97;6u, never CSI 65;6u.
		return int(kittyBaseRune(ev.Rune)), 'u', true
	case KeyEnter:
		return 13, 'u', true
	case KeyTab:
		return 9, 'u', true
	case KeyBackspace:
		return 127, 'u', true
	case KeyEscape:
		return 27, 'u', true
	case KeyUp:
		return 1, 'A', true
	case KeyDown:
		return 1, 'B', true
	case KeyRight:
		return 1, 'C', true
	case KeyLeft:
		return 1, 'D', true
	case KeyHome:
		return 1, 'H', true
	case KeyEnd:
		return 1, 'F', true
	case KeyInsert:
		return 2, '~', true
	case KeyDelete:
		return 3, '~', true
	case KeyPageUp:
		return 5, '~', true
	case KeyPageDown:
		return 6, '~', true
	case KeyF1:
		return 1, 'P', true
	case KeyF2:
		return 1, 'Q', true
	case KeyF3:
		return 1, 'R', true
	case KeyF4:
		return 1, 'S', true
	case KeyF5:
		return 15, '~', true
	case KeyF6:
		return 17, '~', true
	case KeyF7:
		return 18, '~', true
	case KeyF8:
		return 19, '~', true
	case KeyF9:
		return 20, '~', true
	case KeyF10:
		return 21, '~', true
	case KeyF11:
		return 23, '~', true
	case KeyF12:
		return 24, '~', true
	}
	return 0, 0, false
}

// kittyModParam is the kitty modifier parameter: 1 + shift + 2*alt + 4*ctrl +
// 8*super. Super never reaches here in the UI, which keeps it local, but the
// bit is part of the wire format.
func kittyModParam(mods Mods) int {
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
	if mods&Super != 0 {
		n += 8
	}
	return n
}

// kittyText renders the associated-text field as decimal code points. The
// protocol forbids control codes in it, so a text containing one is omitted
// rather than truncated.
func kittyText(ev Event) []byte {
	s := ev.Text
	if s == "" {
		if ev.Key != KeyRune || ev.Mods&Ctrl != 0 || ev.Rune == 0 {
			return nil
		}
		s = string(ev.Rune)
	}
	var b []byte
	for _, r := range s {
		if unicode.IsControl(r) {
			return nil
		}
		if len(b) > 0 {
			b = append(b, ':')
		}
		b = strconv.AppendInt(b, int64(r), 10)
	}
	return b
}

// kittyBaseRune returns the unshifted code point of a character key. Letters
// are case-folded; the ASCII punctuation pairs are the US layout, the only
// mapping the UI can derive from the character alone when the keyboard layout
// does not expose a base key.
func kittyBaseRune(r rune) rune {
	if unicode.IsUpper(r) {
		return unicode.ToLower(r)
	}
	if base, ok := shiftedBaseRune(r); ok {
		return base
	}
	return r
}

func shiftedBaseRune(r rune) (rune, bool) {
	switch r {
	case '!':
		return '1', true
	case '@':
		return '2', true
	case '#':
		return '3', true
	case '$':
		return '4', true
	case '%':
		return '5', true
	case '^':
		return '6', true
	case '&':
		return '7', true
	case '*':
		return '8', true
	case '(':
		return '9', true
	case ')':
		return '0', true
	case '_':
		return '-', true
	case '+':
		return '=', true
	case '{':
		return '[', true
	case '}':
		return ']', true
	case '|':
		return '\\', true
	case ':':
		return ';', true
	case '"':
		return '\'', true
	case '<':
		return ',', true
	case '>':
		return '.', true
	case '?':
		return '/', true
	case '~':
		return '`', true
	}
	return 0, false
}

// encodeModifyOtherKeys implements xterm's modifyOtherKeys levels, emitting
// CSI 27 ; modifier ; code ~. Cursor, editing-keypad and function keys keep
// their legacy modifier parameter; the protocol exists to report the keys the
// legacy encoding collapses (Ctrl+I vs Tab, Ctrl+M vs Enter).
//
// Level 1 only encodes chords the legacy encoding cannot express:
//
//   - printable keys need Ctrl+Shift (Ctrl alone, and Ctrl+Alt, have a control
//     byte with an optional ESC prefix that carries the modifiers);
//   - Tab needs Ctrl (Shift+Tab is CSI Z, Alt+Tab is ESC HT);
//   - Enter and Escape need a modifier other than Alt (ESC CR and ESC ESC are
//     the traditional Alt forms);
//   - Backspace always stays legacy.
//
// Level 2 encodes every modified printable key plus modified Enter, Tab and
// Escape. Backspace is encoded only with Ctrl, matching xterm, because
// Alt+Backspace already sends ESC DEL.
//
// The key code is the character xterm's keysym names, so Shift+a reports 65
// ('A') while Ctrl+a reports 97 ('a').
func encodeModifyOtherKeys(ev Event, level int) []byte {
	if ev.Mods == 0 {
		return nil
	}
	code := 0
	switch ev.Key {
	case KeyRune:
		if ev.Rune == 0 {
			return nil
		}
		if level == 1 {
			// A control byte already carries Ctrl (and Alt through the ESC
			// prefix); only Shift has no legacy spelling.
			if ev.Mods&Ctrl == 0 || ev.Mods&Shift == 0 {
				return nil
			}
		}
		code = int(ev.Rune)
	case KeyEnter:
		if level == 1 && ev.Mods == Alt {
			return nil
		}
		code = 13
	case KeyTab:
		if level == 1 && (ev.Mods == Shift || ev.Mods == Alt) {
			return nil
		}
		code = 9
	case KeyEscape:
		if level == 1 && ev.Mods == Alt {
			return nil
		}
		code = 27
	case KeyBackspace:
		if level == 1 || ev.Mods&Ctrl == 0 {
			return nil
		}
		code = 127
	case KeyNone, KeyDelete, KeyInsert, KeyHome, KeyEnd, KeyPageUp, KeyPageDown,
		KeyUp, KeyDown, KeyLeft, KeyRight,
		KeyF1, KeyF2, KeyF3, KeyF4, KeyF5, KeyF6, KeyF7, KeyF8, KeyF9, KeyF10, KeyF11, KeyF12:
		// Cursor, editing-keypad and function keys already carry the
		// modifier in the legacy encoding.
		return nil
	}
	out := make([]byte, 0, 16)
	out = append(out, "\x1b[27;"...)
	out = strconv.AppendInt(out, int64(modParam(ev.Mods)), 10)
	out = append(out, ';')
	out = strconv.AppendInt(out, int64(code), 10)
	out = append(out, '~')
	return out
}

// EncodeText returns committed text input (typing, IME commit, paste source).
func EncodeText(text string) []byte { return []byte(text) }

// EncodePaste wraps text in bracketed-paste markers when the application has
// enabled them.
func EncodePaste(text string, bracketed bool) []byte {
	return EncodePasteBytes([]byte(text), bracketed)
}

// MaxChunkSize bounds one PaneInput chunk so it fits the worker PTY write
// queue and wire frame limits. Larger pastes are split at this boundary.
const MaxChunkSize = 1 << 20

// PasteChunks splits a paste into PaneInput-sized frames no larger than limit,
// including any bracketed-paste markers. Each chunk is a fresh copy so callers
// may hand it to an asynchronous encoder. limit values below the marker size
// are raised to fit one byte of payload with both markers.
func PasteChunks(data []byte, bracketed bool, limit int) [][]byte {
	if len(data) == 0 {
		return nil
	}
	if limit <= 0 {
		limit = MaxChunkSize
	}
	startMark, endMark := 0, 0
	if bracketed {
		startMark, endMark = 6, 6
	}
	if limit <= startMark+endMark {
		limit = startMark + endMark + 1
	}
	var out [][]byte
	for off := 0; off < len(data); {
		rem := len(data) - off
		start := 0
		if off == 0 {
			start = startMark
		}
		capLast := limit - start - endMark
		take := rem
		last := true
		switch {
		case rem <= capLast:
			// Entire remainder fits as the final frame.
		case rem <= limit-start:
			// It would fit without the end marker; split off a small prefix so
			// the last frame keeps room for the marker.
			take = rem - capLast
			last = false
		default:
			take = limit - start
			last = false
		}
		chunk := make([]byte, 0, take+start+endMark)
		if bracketed && off == 0 {
			chunk = append(chunk, "\x1b[200~"...)
		}
		chunk = append(chunk, data[off:off+take]...)
		if bracketed && last {
			chunk = append(chunk, "\x1b[201~"...)
		}
		out = append(out, chunk)
		off += take
	}
	return out
}

// EncodePasteBytes is EncodePaste without the string conversion. An unbracketed
// paste returns data itself; the caller must not reuse it. A bracketed paste
// allocates one payload-sized buffer.
func EncodePasteBytes(data []byte, bracketed bool) []byte {
	if !bracketed {
		return data
	}
	out := make([]byte, 0, len(data)+12)
	out = append(out, "\x1b[200~"...)
	out = append(out, data...)
	out = append(out, "\x1b[201~"...)
	return out
}

// encodeRune encodes a Ctrl/Alt combination. Ctrl+punctuation outside the
// classic ASCII control range has no legacy byte; like xterm it is dropped,
// and only the kitty keyboard protocol can report it.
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
