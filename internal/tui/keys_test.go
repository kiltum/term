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
		"\x1b[A":        {key: keyUp},
		"\x1b[B":        {key: keyDown},
		"\x1b[C":        {key: keyRight},
		"\x1b[D":        {key: keyLeft},
		"\x1bOA":        {key: keyUp},
		"\x1bOP":        {key: keyF1},
		"\x1b[1;5A":     {key: keyUp, mods: modCtrl},
		"\x1b[3~":       {key: keyDelete},
		"\x1b[5~":       {key: keyPageUp},
		"\x1b[6~":       {key: keyPageDown},
		"\x1b[15~":      {key: keyF5},
		"\x1b[24~":      {key: keyF12},
		"\x1b[Z":        {key: keyTab, mods: modShift},
		"\x1b[1;3H":     {key: keyHome, mods: modAlt},
		"\x1b[1;2P":     {key: keyF1, mods: modShift},
		"\x1b[1;2Q":     {key: keyF2, mods: modShift},
		"\x1b[1;2R":     {key: keyF3, mods: modShift},
		"\x1b[1;2S":     {key: keyF4, mods: modShift},
		"\x1b[27;5;99~": {key: keyRune, rune: 'c', mods: modCtrl},
		"\x1bq":         {key: keyRune, rune: 'q', mods: modAlt},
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

// TestParseOpenPasteIsHeld pins that a paste split across reads is kept, not
// dropped when the flush timer fires without a terminator.
func TestParseOpenPasteIsHeld(t *testing.T) {
	items, consumed, incomplete := parse([]byte("a\x1b[200~hel"), true)
	if !incomplete || consumed != 1 {
		t.Fatalf("open paste consumed=%d incomplete=%v", consumed, incomplete)
	}
	if len(items) != 1 || string(items[0].text) != "a" {
		t.Fatalf("text before paste = %+v", items)
	}
	held := append([]byte(nil), []byte("a\x1b[200~hel")[consumed:]...)
	items, _, incomplete = parse(append(held, "lo\x1b[201~"...), false)
	if incomplete || len(items) != 1 || items[0].kind != itemPaste || string(items[0].paste) != "hello" {
		t.Fatalf("finished paste = %+v incomplete=%v", items, incomplete)
	}
}

// TestParsePasteRemainderKeepsWarning pins that bytes after an embedded
// ESC[201~ in the same read cannot bypass the paste policy.
func TestParsePasteRemainderKeepsWarning(t *testing.T) {
	items, consumed, _ := parse([]byte("\x1b[200~one\x1b[201~\rrm -rf x\r"), true)
	if consumed != len("\x1b[200~one\x1b[201~\rrm -rf x\r") {
		t.Fatalf("consumed=%d", consumed)
	}
	if len(items) != 2 || items[0].kind != itemPaste || string(items[0].paste) != "one" {
		t.Fatalf("first paste = %+v", items)
	}
	if items[1].kind != itemPaste || string(items[1].paste) != "\rrm -rf x\r" {
		t.Fatalf("remainder not routed through paste = %+v", items[1])
	}
	// Plain text after the marker is still ordinary typing.
	items, _, _ = parse([]byte("\x1b[200~one\x1b[201~plain"), true)
	if len(items) != 2 || items[1].kind != itemText || string(items[1].text) != "plain" {
		t.Fatalf("plain remainder = %+v", items)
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

// TestParseSplitEscapeTimeout pins that a CSI/SS3 fragment flushed by the
// timeout is consumed whole. Leaving the tail as literal text put stray
// characters into the pane.
func TestParseSplitEscapeTimeout(t *testing.T) {
	cases := []string{"\x1bO", "\x1b[1;5"}
	for _, p := range cases {
		items, consumed, incomplete := parse([]byte(p), false)
		if !incomplete || consumed != 0 || len(items) != 0 {
			t.Fatalf("%q held = %+v consumed=%d incomplete=%v", p, items, consumed, incomplete)
		}
		items, consumed, incomplete = parse([]byte(p), true)
		if incomplete || consumed != len(p) {
			t.Fatalf("%q timeout consumed=%d incomplete=%v", p, consumed, incomplete)
		}
		if len(items) != 1 || items[0].kind != itemEvent || items[0].ev.key != keyEscape {
			t.Fatalf("%q timeout = %+v, want one Escape event", p, items)
		}
	}
}

// TestParseSplitEscapeArrivesNextTick pins that a split CSI/SS3 sequence
// finishes cleanly when the rest arrives on the next tick.
func TestParseSplitEscapeArrivesNextTick(t *testing.T) {
	cases := []struct {
		first, rest string
		want        keyEvent
	}{
		{"\x1bO", "A", keyEvent{key: keyUp}},
		{"\x1b[1;5", "A", keyEvent{key: keyUp, mods: modCtrl}},
	}
	for _, c := range cases {
		items, consumed, incomplete := parse([]byte(c.first), false)
		if !incomplete || consumed != 0 || len(items) != 0 {
			t.Fatalf("%q held = %+v consumed=%d incomplete=%v", c.first, items, consumed, incomplete)
		}
		items, consumed, incomplete = parse([]byte(c.first+c.rest), false)
		if incomplete || consumed != len(c.first)+len(c.rest) {
			t.Fatalf("%q finished consumed=%d incomplete=%v", c.first, consumed, incomplete)
		}
		if len(items) != 1 || items[0].kind != itemEvent || items[0].ev != c.want {
			t.Fatalf("%q finished = %+v, want %+v", c.first, items, c.want)
		}
	}
}

// TestEncodeEventCtrlFallback pins that the literal text fallback is only used
// for unmodified runes; Ctrl+; produces nothing instead of a bare ';'.
func TestEncodeEventCtrlFallback(t *testing.T) {
	ctrl := keyEvent{key: keyRune, rune: ';', mods: modCtrl}
	if got := encodeEvent(ctrl, vt.Modes{}); len(got) != 0 {
		t.Fatalf("ctrl+; encoded %q, want no bytes", got)
	}
	plain := keyEvent{key: keyRune, rune: ';'}
	if got := string(encodeEvent(plain, vt.Modes{})); got != ";" {
		t.Fatalf("plain ; encoded %q, want %q", got, ";")
	}
}

func TestParseDoubleEscape(t *testing.T) {
	items, consumed, incomplete := parse([]byte{0x1b, 0x1b}, true)
	if incomplete || consumed != 2 {
		t.Fatalf("double ESC = consumed %d incomplete %v", consumed, incomplete)
	}
	if len(items) != 2 {
		t.Fatalf("double ESC items = %+v, want two Escape events", items)
	}
	for _, it := range items {
		if it.kind != itemEvent || it.ev.key != keyEscape || it.ev.mods != 0 {
			t.Fatalf("double ESC item = %+v", it)
		}
	}
}
