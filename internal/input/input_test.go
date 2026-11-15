package input

import (
	"testing"

	"github.com/kiltum/term/vt"
)

func TestEncodeKeys(t *testing.T) {
	legacy := vt.Modes{}
	app := vt.Modes{ApplicationCursor: true}

	tests := []struct {
		name  string
		key   Key
		r     rune
		mods  Mods
		modes vt.Modes
		want  string
	}{
		{"enter", KeyEnter, 0, 0, legacy, "\r"},
		{"alt-enter", KeyEnter, 0, Alt, legacy, "\x1b\r"},
		{"tab", KeyTab, 0, 0, legacy, "\t"},
		{"shift-tab", KeyTab, 0, Shift, legacy, "\x1b[Z"},
		{"backspace", KeyBackspace, 0, 0, legacy, "\x7f"},
		{"ctrl-backspace", KeyBackspace, 0, Ctrl, legacy, "\x08"},
		{"alt-backspace", KeyBackspace, 0, Alt, legacy, "\x1b\x7f"},
		{"escape", KeyEscape, 0, 0, legacy, "\x1b"},
		{"up", KeyUp, 0, 0, legacy, "\x1b[A"},
		{"up-app", KeyUp, 0, 0, app, "\x1bOA"},
		{"ctrl-up", KeyUp, 0, Ctrl, legacy, "\x1b[1;5A"},
		{"shift-down", KeyDown, 0, Shift, legacy, "\x1b[1;2B"},
		{"left", KeyLeft, 0, 0, legacy, "\x1b[D"},
		{"right-app", KeyRight, 0, 0, app, "\x1bOC"},
		{"home", KeyHome, 0, 0, legacy, "\x1b[H"},
		{"shift-home", KeyHome, 0, Shift, legacy, "\x1b[1;2H"},
		{"end", KeyEnd, 0, 0, legacy, "\x1b[F"},
		{"insert", KeyInsert, 0, 0, legacy, "\x1b[2~"},
		{"delete", KeyDelete, 0, 0, legacy, "\x1b[3~"},
		{"ctrl-delete", KeyDelete, 0, Ctrl, legacy, "\x1b[3;5~"},
		{"pageup", KeyPageUp, 0, 0, legacy, "\x1b[5~"},
		{"pagedown", KeyPageDown, 0, 0, legacy, "\x1b[6~"},
		{"f1", KeyF1, 0, 0, legacy, "\x1bOP"},
		{"ctrl-f1", KeyF1, 0, Ctrl, legacy, "\x1b[1;5P"},
		{"f4", KeyF4, 0, 0, legacy, "\x1bOS"},
		{"f5", KeyF5, 0, 0, legacy, "\x1b[15~"},
		{"f12", KeyF12, 0, 0, legacy, "\x1b[24~"},
		{"ctrl-a", KeyRune, 'a', Ctrl, legacy, "\x01"},
		{"ctrl-A", KeyRune, 'A', Ctrl, legacy, "\x01"},
		{"ctrl-bracket", KeyRune, '[', Ctrl, legacy, "\x1b"},
		{"ctrl-space", KeyRune, ' ', Ctrl, legacy, "\x00"},
		{"ctrl-question", KeyRune, '?', Ctrl, legacy, "\x7f"},
		{"alt-x", KeyRune, 'x', Alt, legacy, "\x1bx"},
		{"ctrl-alt-c", KeyRune, 'c', Ctrl | Alt, legacy, "\x1b\x03"},
		{"plain", KeyRune, 'a', 0, legacy, ""},
		{"super", KeyRune, 'a', Super, legacy, ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := string(Encode(tc.key, tc.r, tc.mods, tc.modes)); got != tc.want {
				t.Fatalf("Encode() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEncodePaste(t *testing.T) {
	if got := string(EncodePaste("hi", false)); got != "hi" {
		t.Fatalf("plain paste = %q", got)
	}
	if got := string(EncodePaste("hi", true)); got != "\x1b[200~hi\x1b[201~" {
		t.Fatalf("bracketed paste = %q", got)
	}
}
