package control

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/kiltum/term/internal/input"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/vt"
)

// SendKeys encodes and writes named keys such as "ctrl+c", "shift+tab" or
// "f5". Key names follow the UI keybindings vocabulary; single runes are
// allowed.
func (s *Session) SendKeys(id protocol.PaneID, keys []string) error {
	modes, err := s.Modes(id)
	if err != nil {
		return err
	}
	var buf []byte
	for _, spec := range keys {
		data, err := encodeKeySpec(spec, modes)
		if err != nil {
			return err
		}
		buf = append(buf, data...)
	}
	return s.Send(id, buf)
}

func encodeKeySpec(spec string, modes vt.Modes) ([]byte, error) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(spec)), "+")
	if len(parts) == 0 || parts[len(parts)-1] == "" {
		return nil, fmt.Errorf("control: empty key spec")
	}
	var mods input.Mods
	for _, part := range parts[:len(parts)-1] {
		switch part {
		case "ctrl", "control":
			mods |= input.Ctrl
		case "alt", "option":
			mods |= input.Alt
		case "shift":
			mods |= input.Shift
		case "cmd", "command", "super", "meta":
			// Window-level modifiers never reach a child process.
			return nil, fmt.Errorf("control: key spec %q uses a window modifier", spec)
		default:
			return nil, fmt.Errorf("control: unknown modifier %q", part)
		}
	}
	name := parts[len(parts)-1]
	key, r, ok := keyName(name)
	if !ok {
		return nil, fmt.Errorf("control: unknown key %q", name)
	}
	if key == input.KeyRune {
		if mods&input.Shift != 0 && unicode.IsLetter(r) {
			r = unicode.ToUpper(r)
		}
	}
	return input.EncodeEvent(input.Event{Key: key, Rune: r, Mods: mods}, modes), nil
}

func keyName(name string) (input.Key, rune, bool) {
	switch name {
	case "enter", "return":
		return input.KeyEnter, 0, true
	case "tab":
		return input.KeyTab, 0, true
	case "backspace":
		return input.KeyBackspace, 0, true
	case "escape", "esc":
		return input.KeyEscape, 0, true
	case "delete", "del":
		return input.KeyDelete, 0, true
	case "insert", "ins":
		return input.KeyInsert, 0, true
	case "home":
		return input.KeyHome, 0, true
	case "end":
		return input.KeyEnd, 0, true
	case "pageup", "page-up", "pgup":
		return input.KeyPageUp, 0, true
	case "pagedown", "page-down", "pgdn":
		return input.KeyPageDown, 0, true
	case "up", "arrowup":
		return input.KeyUp, 0, true
	case "down", "arrowdown":
		return input.KeyDown, 0, true
	case "left", "arrowleft":
		return input.KeyLeft, 0, true
	case "right", "arrowright":
		return input.KeyRight, 0, true
	case "space":
		return input.KeyRune, ' ', true
	case "f1":
		return input.KeyF1, 0, true
	case "f2":
		return input.KeyF2, 0, true
	case "f3":
		return input.KeyF3, 0, true
	case "f4":
		return input.KeyF4, 0, true
	case "f5":
		return input.KeyF5, 0, true
	case "f6":
		return input.KeyF6, 0, true
	case "f7":
		return input.KeyF7, 0, true
	case "f8":
		return input.KeyF8, 0, true
	case "f9":
		return input.KeyF9, 0, true
	case "f10":
		return input.KeyF10, 0, true
	case "f11":
		return input.KeyF11, 0, true
	case "f12":
		return input.KeyF12, 0, true
	}
	runes := []rune(name)
	if len(runes) == 1 {
		return input.KeyRune, runes[0], true
	}
	return input.KeyNone, 0, false
}
