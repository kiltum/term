package tui

import (
	"strings"
	"testing"

	"github.com/kiltum/term/internal/input"
	"github.com/kiltum/term/vt"
)

func TestParseTextAndControl(t *testing.T) {
	items, consumed, incomplete := parse([]byte("abc"), true)
	if incomplete || consumed != 3 || len(items) != 1 || string(items[0].text) != "abc" {
		t.Fatalf("text parse = %+v consumed=%d incomplete=%v", items, consumed, incomplete)
	}
	items, _, _ = parse([]byte{0x03}, true) // Ctrl+C
	if len(items) != 1 || items[0].ev.rune != 'c' || items[0].ev.mods != modCtrl {
		t.Fatalf("ctrl-c = %+v", items)
	}
	items, _, _ = parse([]byte{0x0d}, true)
	if len(items) != 1 || items[0].ev.key != keyEnter {
		t.Fatalf("enter = %+v", items)
	}
}

func TestParseEscapeSequences(t *testing.T) {
	cases := map[string]keyEvent{
		"\x1b[A":    {key: keyUp},
		"\x1b[B":    {key: keyDown},
		"\x1b[C":    {key: keyRight},
		"\x1b[D":    {key: keyLeft},
		"\x1bOA":    {key: keyUp},
		"\x1bOP":    {key: keyF1},
		"\x1b[1;5A": {key: keyUp, mods: modCtrl},
		"\x1b[3~":   {key: keyDelete},
		"\x1b[5~":   {key: keyPageUp},
		"\x1b[6~":   {key: keyPageDown},
		"\x1b[15~":  {key: keyF5},
		"\x1b[24~":  {key: keyF12},
		"\x1b[Z":    {key: keyTab, mods: modShift},
		"\x1b[1;3H": {key: keyHome, mods: modAlt},
		"\x1bq":     {key: keyRune, rune: 'q', mods: modAlt},
	}
	for seq, want := range cases {
		items, _, incomplete := parse([]byte(seq), true)
		if incomplete {
			t.Fatalf("%q: incomplete", seq)
		}
		if len(items) != 1 || items[0].kind != itemEvent || items[0].ev != want {
			t.Fatalf("%q = %+v, want %+v", seq, items, want)
		}
	}
}

func TestParseLoneEscapeWaits(t *testing.T) {
	if _, _, incomplete := parse([]byte("\x1b"), false); !incomplete {
		t.Fatal("lone ESC was not held for more input")
	}
	items, _, incomplete := parse([]byte("\x1b"), true)
	if incomplete || len(items) != 1 || items[0].ev.key != keyEscape {
		t.Fatalf("flush ESC = %+v", items)
	}
}

func TestParseBracketedPaste(t *testing.T) {
	in := "a\x1b[200~hello\nworld\x1b[201~b"
	items, consumed, incomplete := parse([]byte(in), true)
	if incomplete || consumed != len(in) {
		t.Fatalf("consumed=%d incomplete=%v", consumed, incomplete)
	}
	if len(items) != 3 {
		t.Fatalf("items = %+v", items)
	}
	if string(items[0].text) != "a" || string(items[2].text) != "b" {
		t.Fatalf("surrounding text = %+v", items)
	}
	if items[1].kind != itemPaste || string(items[1].paste) != "hello\nworld" {
		t.Fatalf("paste = %+v", items[1])
	}
}

// TestEncodeEventRespectsModes pins the re-encoding: the local terminal's
// arrows become what the application asked for.
func TestEncodeEventRespectsModes(t *testing.T) {
	up := keyEvent{key: keyUp}
	if got := string(encodeEvent(up, vt.Modes{})); got != "\x1b[A" {
		t.Fatalf("normal arrows = %q", got)
	}
	if got := string(encodeEvent(up, vt.Modes{ApplicationCursor: true})); got != "\x1bOA" {
		t.Fatalf("application arrows = %q", got)
	}
	ctrlC := keyEvent{key: keyRune, rune: 'c', mods: modCtrl}
	if got := encodeEvent(ctrlC, vt.Modes{}); string(got) != "\x03" {
		t.Fatalf("ctrl-c encoding = %q", got)
	}
}

func TestEncodeTextKittyAllKeys(t *testing.T) {
	if got := string(encodeText([]byte("hi"), vt.Modes{})); got != "hi" {
		t.Fatalf("plain text = %q", got)
	}
	kitty := vt.Modes{KittyKeyboardFlags: input.KittyReportAllKeys}
	got := string(encodeText([]byte("hi"), kitty))
	if !strings.Contains(got, "104") || !strings.Contains(got, "105") {
		t.Fatalf("kitty text = %q, want CSI-u for h and i", got)
	}
}
