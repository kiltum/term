// Package tui is a text-mode client for the term core. It renders a session
// with ANSI escapes inside another terminal and forwards input, for hosts and
// environments where the graphical client cannot run (servers, serial or
// air-gapped paths, low-memory machines). It reuses the same core protocol,
// client mirror and key encoder as the GUI; features that need pixels
// (inline images), pointer selection and scrollback browsing are out of scope.
package tui

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kiltum/term/internal/policy"
)

// item is one decoded input step: a key event, a literal text run or a
// bracketed paste.
type item struct {
	ev    keyEvent
	text  []byte
	paste []byte
	kind  itemKind
}

type itemKind uint8

const (
	itemEvent itemKind = iota
	itemText
	itemPaste
)

// keyEvent is the subset of internal/input.Event the parser produces.
type keyEvent struct {
	key  keyID
	rune rune
	mods mods
}

type keyID uint8

const (
	keyNone keyID = iota
	keyRune
	keyEnter
	keyTab
	keyBackspace
	keyEscape
	keyDelete
	keyInsert
	keyHome
	keyEnd
	keyPageUp
	keyPageDown
	keyUp
	keyDown
	keyLeft
	keyRight
	keyF1
	keyF2
	keyF3
	keyF4
	keyF5
	keyF6
	keyF7
	keyF8
	keyF9
	keyF10
	keyF11
	keyF12
)

type mods uint8

const (
	modCtrl mods = 1 << iota
	modAlt
	modShift
)

// parse decodes terminal input bytes. consumed counts the bytes handled; when
// incomplete is true the tail of p is a partial escape or UTF-8 sequence and
// the caller should wait for more input (or call parse again with final=true
// to treat a lone ESC as the Escape key).
func parse(p []byte, final bool) (items []item, consumed int, incomplete bool) {
	var text []byte
	flush := func() {
		if len(text) > 0 {
			items = append(items, item{kind: itemText, text: append([]byte(nil), text...)})
			text = text[:0]
		}
	}
	i := 0
	for i < len(p) {
		b := p[i]
		switch {
		case b == 0x1b:
			rest := p[i+1:]
			if len(rest) == 0 {
				if !final {
					flush()
					return items, i, true
				}
				flush()
				items = append(items, item{kind: itemEvent, ev: keyEvent{key: keyEscape}})
				i++
				continue
			}
			switch rest[0] {
			case '[':
				// CSI: ESC [ params final
				end := -1
				for j := 1; j < len(rest); j++ {
					if rest[j] >= 0x40 && rest[j] <= 0x7e {
						end = j
						break
					}
				}
				if end < 0 {
					if !final {
						flush()
						return items, i, true
					}
					flush()
					items = append(items, item{kind: itemEvent, ev: keyEvent{key: keyEscape}})
					i = len(p) // drop the whole fragment
					continue
				}
				body := string(rest[1:end])
				finalByte := rest[end]
				// Bracketed paste: ESC [ 2 0 0 ~ ... ESC [ 2 0 1 ~
				if body == "200" && finalByte == '~' {
					start := i + 2 + end
					stop := -1
					for j := start; j+6 <= len(p); j++ {
						if string(p[j:j+6]) == "\x1b[201~" {
							stop = j
							break
						}
					}
					if stop < 0 {
						// The outer terminal always ends a paste, so hold an
						// open one across flush ticks instead of dropping it.
						flush()
						return items, i, true
					}
					flush()
					items = append(items, item{kind: itemPaste, paste: append([]byte(nil), p[start:stop]...)})
					i = stop + 6
					// A clipboard containing ESC[201~ ends the paste early.
					// Control-bearing bytes that follow in the same read are
					// routed through the paste warning instead of becoming
					// live key events. The protocol itself cannot tell the
					// remaining bytes apart across reads.
					if rest := p[i:]; len(rest) > 0 && policy.PasteNeedsWarningBytes(rest) {
						items = append(items, item{kind: itemPaste, paste: append([]byte(nil), rest...)})
						i = len(p)
					}
					continue
				}
				if ev, ok := parseCSI(body, finalByte); ok {
					flush()
					items = append(items, item{kind: itemEvent, ev: ev})
				}
				i += end + 2
				continue
			case 'O':
				// SS3: ESC O final
				if len(rest) < 2 {
					if !final {
						flush()
						return items, i, true
					}
					flush()
					items = append(items, item{kind: itemEvent, ev: keyEvent{key: keyEscape}})
					i = len(p) // drop the whole fragment
					continue
				}
				if ev, ok := parseSS3(rest[1]); ok {
					flush()
					items = append(items, item{kind: itemEvent, ev: ev})
				}
				i += 3
				continue
			default:
				if rest[0] == 0x1b {
					// Two consecutive ESCs are two Escape presses; do not
					// decode the second ESC as an Alt-modified RuneError.
					flush()
					items = append(items, item{kind: itemEvent, ev: keyEvent{key: keyEscape}})
					i++
					continue
				}
				// Alt+key.
				r, size := utf8.DecodeRune(rest)
				if r == utf8.RuneError && size <= 1 && !final {
					flush()
					return items, i, true
				}
				flush()
				items = append(items, item{kind: itemEvent, ev: keyEvent{key: keyRune, rune: r, mods: modAlt}})
				i += 1 + size
				continue
			}
		case b < 0x20 || b == 0x7f:
			flush()
			if ev, ok := parseControl(b); ok {
				items = append(items, item{kind: itemEvent, ev: ev})
			}
			i++
		default:
			r, size := utf8.DecodeRune(p[i:])
			if r == utf8.RuneError && size <= 1 {
				if !final && i+utf8.UTFMax > len(p) {
					flush()
					return items, i, true
				}
				i++ // invalid byte; drop
				continue
			}
			text = append(text, p[i:i+size]...)
			i += size
		}
	}
	flush()
	return items, i, false
}

// parseControl maps a C0 byte to a key event.
func parseControl(b byte) (keyEvent, bool) {
	switch b {
	case 0x00:
		return keyEvent{key: keyRune, rune: ' ', mods: modCtrl}, true
	case 0x0d, 0x0a:
		return keyEvent{key: keyEnter}, true
	case 0x09:
		return keyEvent{key: keyTab}, true
	case 0x08, 0x7f:
		return keyEvent{key: keyBackspace}, true
	case 0x1c:
		return keyEvent{key: keyRune, rune: '\\', mods: modCtrl}, true
	}
	if b >= 0x01 && b <= 0x1a {
		return keyEvent{key: keyRune, rune: rune('a' + b - 1), mods: modCtrl}, true
	}
	return keyEvent{}, false
}

// parseCSI decodes a CSI sequence body and final byte.
func parseCSI(body string, final byte) (keyEvent, bool) {
	parts := strings.Split(body, ";")
	num := func(s string, def int) int {
		if s == "" {
			return def
		}
		n, err := strconv.Atoi(s)
		if err != nil {
			return def
		}
		return n
	}
	m := mods(0)
	if len(parts) > 1 {
		m = decodeMods(num(parts[1], 1))
	}
	// xterm modifyOtherKeys: CSI 27;mods;code~
	if final == '~' && len(parts) == 3 && parts[0] == "27" {
		return parseXtermKey(num(parts[2], 0), m)
	}
	first := num(parts[0], 1)
	switch final {
	case 'P':
		return keyEvent{key: keyF1, mods: m}, true
	case 'Q':
		return keyEvent{key: keyF2, mods: m}, true
	case 'R':
		return keyEvent{key: keyF3, mods: m}, true
	case 'S':
		return keyEvent{key: keyF4, mods: m}, true
	case 'A':
		return keyEvent{key: keyUp, mods: m}, true
	case 'B':
		return keyEvent{key: keyDown, mods: m}, true
	case 'C':
		return keyEvent{key: keyRight, mods: m}, true
	case 'D':
		return keyEvent{key: keyLeft, mods: m}, true
	case 'H':
		return keyEvent{key: keyHome, mods: m}, true
	case 'F':
		return keyEvent{key: keyEnd, mods: m}, true
	case 'Z':
		return keyEvent{key: keyTab, mods: modShift}, true
	case '~':
		switch first {
		case 1, 7:
			return keyEvent{key: keyHome, mods: m}, true
		case 2:
			return keyEvent{key: keyInsert, mods: m}, true
		case 3:
			return keyEvent{key: keyDelete, mods: m}, true
		case 4, 8:
			return keyEvent{key: keyEnd, mods: m}, true
		case 5:
			return keyEvent{key: keyPageUp, mods: m}, true
		case 6:
			return keyEvent{key: keyPageDown, mods: m}, true
		case 11, 12, 13, 14:
			return keyEvent{key: keyF1 + keyID(first-11), mods: m}, true
		case 15:
			return keyEvent{key: keyF5, mods: m}, true
		case 17, 18, 19, 20, 21:
			return keyEvent{key: keyF6 + keyID(first-17), mods: m}, true
		case 23, 24:
			return keyEvent{key: keyF11 + keyID(first-23), mods: m}, true
		}
	}
	return keyEvent{}, false
}

// parseXtermKey maps the code of CSI 27;mods;code~ (modifyOtherKeys).
func parseXtermKey(code int, m mods) (keyEvent, bool) {
	switch code {
	case 27:
		return keyEvent{key: keyEscape, mods: m}, true
	case 13:
		return keyEvent{key: keyEnter, mods: m}, true
	case 9:
		return keyEvent{key: keyTab, mods: m}, true
	case 8, 127:
		return keyEvent{key: keyBackspace, mods: m}, true
	}
	if code >= 32 && code <= 0x10ffff {
		return keyEvent{key: keyRune, rune: rune(code), mods: m}, true
	}
	return keyEvent{}, false
}

// parseSS3 decodes an SS3 final byte.
func parseSS3(final byte) (keyEvent, bool) {
	switch final {
	case 'A':
		return keyEvent{key: keyUp}, true
	case 'B':
		return keyEvent{key: keyDown}, true
	case 'C':
		return keyEvent{key: keyRight}, true
	case 'D':
		return keyEvent{key: keyLeft}, true
	case 'H':
		return keyEvent{key: keyHome}, true
	case 'F':
		return keyEvent{key: keyEnd}, true
	case 'P', 'Q', 'R', 'S':
		return keyEvent{key: keyF1 + keyID(final-'P')}, true
	}
	return keyEvent{}, false
}

// decodeMods converts an xterm modifier parameter (1 + bitmask) to mods.
func decodeMods(n int) mods {
	if n <= 1 {
		return 0
	}
	bit := n - 1
	var m mods
	if bit&1 != 0 {
		m |= modShift
	}
	if bit&2 != 0 {
		m |= modAlt
	}
	if bit&4 != 0 {
		m |= modCtrl
	}
	return m
}

// String renders an event for tests.
func (e keyEvent) String() string {
	return fmt.Sprintf("%d/%q/%d", e.key, e.rune, e.mods)
}
