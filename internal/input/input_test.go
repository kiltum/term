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
		// Ctrl+punctuation has no legacy C0 encoding (xterm drops it too); the
		// kitty keyboard protocol is what lets an application see the chord.
		{"ctrl-minus", KeyRune, '-', Ctrl, legacy, ""},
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
	// The byte form does not copy an unbracketed payload; a large paste must
	// not double its memory before it reaches the PTY.
	data := []byte("hi")
	out := EncodePasteBytes(data, false)
	if len(out) != 2 || &out[0] != &data[0] {
		t.Fatal("unbracketed EncodePasteBytes copied the payload")
	}
	if got := string(EncodePasteBytes(data, true)); got != "\x1b[200~hi\x1b[201~" {
		t.Fatalf("bracketed byte paste = %q", got)
	}
}

// TestEncodeModifyOtherKeys covers xterm's CSI 27;mod;code~ form at both
// levels. The expected sequences follow xterm's input.c: level 1 leaves every
// chord with a traditional spelling alone; level 2 reports all modified
// printable keys plus modified Enter/Tab/Escape, and Ctrl+Backspace.
func TestEncodeModifyOtherKeys(t *testing.T) {
	l1 := vt.Modes{ModifyOtherKeys: 1}
	l2 := vt.Modes{ModifyOtherKeys: 2}

	tests := []struct {
		name  string
		key   Key
		r     rune
		mods  Mods
		modes vt.Modes
		want  string
	}{
		// Level 1: chords with no traditional encoding are reported.
		{"l1 ctrl-shift-a", KeyRune, 'A', Ctrl | Shift, l1, "\x1b[27;6;65~"},
		{"l1 ctrl-shift-alt-a", KeyRune, 'A', Ctrl | Alt | Shift, l1, "\x1b[27;8;65~"},
		{"l1 ctrl-enter", KeyEnter, 0, Ctrl, l1, "\x1b[27;5;13~"},
		{"l1 ctrl-tab", KeyTab, 0, Ctrl, l1, "\x1b[27;5;9~"},
		{"l1 ctrl-escape", KeyEscape, 0, Ctrl, l1, "\x1b[27;5;27~"},

		// Level 1: traditional encodings are preserved.
		{"l1 ctrl-a", KeyRune, 'a', Ctrl, l1, "\x01"},
		{"l1 ctrl-bracket", KeyRune, '[', Ctrl, l1, "\x1b"},
		{"l1 ctrl-alt-a", KeyRune, 'a', Ctrl | Alt, l1, "\x1b\x01"},
		{"l1 alt-a", KeyRune, 'a', Alt, l1, "\x1ba"},
		{"l1 shift-a", KeyRune, 'A', Shift, l1, ""},
		{"l1 alt-enter", KeyEnter, 0, Alt, l1, "\x1b\r"},
		{"l1 shift-tab", KeyTab, 0, Shift, l1, "\x1b[Z"},
		{"l1 alt-tab", KeyTab, 0, Alt, l1, "\x1b\t"},
		{"l1 alt-escape", KeyEscape, 0, Alt, l1, "\x1b"},
		{"l1 ctrl-backspace", KeyBackspace, 0, Ctrl, l1, "\x08"},
		{"l1 ctrl-delete", KeyDelete, 0, Ctrl, l1, "\x1b[3;5~"},
		{"l1 ctrl-up", KeyUp, 0, Ctrl, l1, "\x1b[1;5A"},

		// Level 2: modified printable keys and the special keys.
		{"l2 ctrl-a", KeyRune, 'a', Ctrl, l2, "\x1b[27;5;97~"},
		{"l2 alt-a", KeyRune, 'a', Alt, l2, "\x1b[27;3;97~"},
		{"l2 shift-a", KeyRune, 'A', Shift, l2, "\x1b[27;2;65~"},
		{"l2 ctrl-shift-a", KeyRune, 'A', Ctrl | Shift, l2, "\x1b[27;6;65~"},
		{"l2 ctrl-alt-a", KeyRune, 'a', Ctrl | Alt, l2, "\x1b[27;7;97~"},
		{"l2 ctrl-space", KeyRune, ' ', Ctrl, l2, "\x1b[27;5;32~"},
		{"l2 shift-space", KeyRune, ' ', Shift, l2, "\x1b[27;2;32~"},
		{"l2 ctrl-enter", KeyEnter, 0, Ctrl, l2, "\x1b[27;5;13~"},
		{"l2 alt-enter", KeyEnter, 0, Alt, l2, "\x1b[27;3;13~"},
		{"l2 shift-tab", KeyTab, 0, Shift, l2, "\x1b[27;2;9~"},
		{"l2 ctrl-tab", KeyTab, 0, Ctrl, l2, "\x1b[27;5;9~"},
		{"l2 alt-escape", KeyEscape, 0, Alt, l2, "\x1b[27;3;27~"},
		{"l2 ctrl-escape", KeyEscape, 0, Ctrl, l2, "\x1b[27;5;27~"},
		{"l2 ctrl-backspace", KeyBackspace, 0, Ctrl, l2, "\x1b[27;5;127~"},
		{"l2 ctrl-alt-backspace", KeyBackspace, 0, Ctrl | Alt, l2, "\x1b[27;7;127~"},

		// Level 2: unmodified specials and keys with a traditional modifier
		// form stay legacy.
		{"l2 enter", KeyEnter, 0, 0, l2, "\r"},
		{"l2 tab", KeyTab, 0, 0, l2, "\t"},
		{"l2 escape", KeyEscape, 0, 0, l2, "\x1b"},
		{"l2 backspace", KeyBackspace, 0, 0, l2, "\x7f"},
		{"l2 alt-backspace", KeyBackspace, 0, Alt, l2, "\x1b\x7f"},
		{"l2 shift-backspace", KeyBackspace, 0, Shift, l2, "\x7f"},
		{"l2 ctrl-delete", KeyDelete, 0, Ctrl, l2, "\x1b[3;5~"},
		{"l2 ctrl-f5", KeyF5, 0, Ctrl, l2, "\x1b[15;5~"},
		{"l2 ctrl-up", KeyUp, 0, Ctrl, l2, "\x1b[1;5A"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := string(Encode(tc.key, tc.r, tc.mods, tc.modes)); got != tc.want {
				t.Fatalf("Encode() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestEncodeKitty covers the disambiguate flag (1), which reports Esc, modified
// printable keys and non-text functional keys in the CSI u grammar while
// leaving plain text, unmodified Enter/Tab/Backspace and all text alone.
func TestEncodeKitty(t *testing.T) {
	k1 := vt.Modes{KittyKeyboardFlags: KittyDisambiguate}
	k8 := vt.Modes{KittyKeyboardFlags: KittyReportAllKeys}

	tests := []struct {
		name  string
		key   Key
		r     rune
		mods  Mods
		modes vt.Modes
		want  string
	}{
		// Disambiguate: text stays text.
		{"k1 plain", KeyRune, 'a', 0, k1, ""},
		{"k1 shift", KeyRune, 'A', Shift, k1, ""},
		{"k1 ctrl-a", KeyRune, 'a', Ctrl, k1, "\x1b[97;5u"},
		{"k1 ctrl-shift-a", KeyRune, 'A', Ctrl | Shift, k1, "\x1b[97;6u"},
		{"k1 alt-a", KeyRune, 'a', Alt, k1, "\x1b[97;3u"},
		{"k1 ctrl-alt-a", KeyRune, 'a', Ctrl | Alt, k1, "\x1b[97;7u"},
		{"k1 ctrl-bracket", KeyRune, '[', Ctrl, k1, "\x1b[91;5u"},
		{"k1 ctrl-space", KeyRune, ' ', Ctrl, k1, "\x1b[32;5u"},

		// Escape is always CSI u; Enter/Tab/Backspace are legacy when
		// unmodified so a shell can still be reset.
		{"k1 escape", KeyEscape, 0, 0, k1, "\x1b[27u"},
		{"k1 ctrl-escape", KeyEscape, 0, Ctrl, k1, "\x1b[27;5u"},
		{"k1 enter", KeyEnter, 0, 0, k1, "\r"},
		{"k1 ctrl-enter", KeyEnter, 0, Ctrl, k1, "\x1b[13;5u"},
		{"k1 tab", KeyTab, 0, 0, k1, "\t"},
		{"k1 ctrl-tab", KeyTab, 0, Ctrl, k1, "\x1b[9;5u"},
		{"k1 backspace", KeyBackspace, 0, 0, k1, "\x7f"},
		{"k1 ctrl-backspace", KeyBackspace, 0, Ctrl, k1, "\x1b[127;5u"},

		// Functional keys use the legacy final with the kitty modifier,
		// omitting the parameter entirely when there is no modifier.
		{"k1 up", KeyUp, 0, 0, k1, "\x1b[A"},
		{"k1 ctrl-up", KeyUp, 0, Ctrl, k1, "\x1b[1;5A"},
		{"k1 home", KeyHome, 0, 0, k1, "\x1b[H"},
		{"k1 insert", KeyInsert, 0, 0, k1, "\x1b[2~"},
		{"k1 ctrl-insert", KeyInsert, 0, Ctrl, k1, "\x1b[2;5~"},
		{"k1 f1", KeyF1, 0, 0, k1, "\x1b[P"},
		{"k1 ctrl-f1", KeyF1, 0, Ctrl, k1, "\x1b[1;5P"},
		{"k1 f5", KeyF5, 0, 0, k1, "\x1b[15~"},
		{"k1 ctrl-f5", KeyF5, 0, Ctrl, k1, "\x1b[15;5~"},

		// Report all keys: text keys also become CSI u.
		{"k8 plain", KeyRune, 'a', 0, k8, "\x1b[97u"},
		{"k8 shift", KeyRune, 'A', Shift, k8, "\x1b[97;2u"},
		{"k8 ctrl-a", KeyRune, 'a', Ctrl, k8, "\x1b[97;5u"},
		{"k8 enter", KeyEnter, 0, 0, k8, "\x1b[13u"},
		{"k8 tab", KeyTab, 0, 0, k8, "\x1b[9u"},
		{"k8 backspace", KeyBackspace, 0, 0, k8, "\x1b[127u"},
		{"k8 escape", KeyEscape, 0, 0, k8, "\x1b[27u"},
		{"k8 up", KeyUp, 0, 0, k8, "\x1b[A"},
		{"k8 f1", KeyF1, 0, 0, k8, "\x1b[P"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := string(Encode(tc.key, tc.r, tc.mods, tc.modes)); got != tc.want {
				t.Fatalf("Encode() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestEncodeKittyEventTypes covers the report-event-types flag (2), including
// kitty's rule that Enter, Tab and Backspace have no release events unless
// report-all-keys is also set.
func TestEncodeKittyEventTypes(t *testing.T) {
	types1 := vt.Modes{KittyKeyboardFlags: KittyDisambiguate | KittyReportEventTypes}
	types8 := vt.Modes{KittyKeyboardFlags: KittyReportAllKeys | KittyReportEventTypes}

	tests := []struct {
		name  string
		ev    Event
		modes vt.Modes
		want  string
	}{
		{"press", Event{Key: KeyRune, Rune: 'a', Mods: Ctrl, Type: Press}, types1, "\x1b[97;5u"},
		{"repeat", Event{Key: KeyRune, Rune: 'a', Mods: Ctrl, Type: Repeat}, types1, "\x1b[97;5:2u"},
		{"release", Event{Key: KeyRune, Rune: 'a', Mods: Ctrl, Type: Release}, types1, "\x1b[97;5:3u"},
		{"functional release", Event{Key: KeyUp, Type: Release}, types1, "\x1b[1;1:3A"},
		{"functional ctrl release", Event{Key: KeyUp, Mods: Ctrl, Type: Release}, types1, "\x1b[1;5:3A"},
		{"escape release", Event{Key: KeyEscape, Type: Release}, types1, "\x1b[27;1:3u"},
		{"enter release", Event{Key: KeyEnter, Type: Release}, types1, ""},
		{"ctrl enter release", Event{Key: KeyEnter, Mods: Ctrl, Type: Release}, types1, ""},
		{"tab release", Event{Key: KeyTab, Type: Release}, types1, ""},
		{"backspace release", Event{Key: KeyBackspace, Type: Release}, types1, ""},
		{"text release", Event{Key: KeyRune, Rune: 'a', Type: Release}, types1, ""},
		{"all enter release", Event{Key: KeyEnter, Type: Release}, types8, "\x1b[13;1:3u"},
		{"all plain release", Event{Key: KeyRune, Rune: 'a', Type: Release}, types8, "\x1b[97;1:3u"},
		{"all shift release", Event{Key: KeyRune, Rune: 'A', Mods: Shift, Type: Release}, types8, "\x1b[97;2:3u"},
		{"all ctrl repeat", Event{Key: KeyRune, Rune: 'a', Mods: Ctrl, Type: Repeat}, types8, "\x1b[97;5:2u"},
		// Without the event-type flag a repeat is a press.
		{"repeat without flag", Event{Key: KeyRune, Rune: 'a', Mods: Ctrl, Type: Repeat}, vt.Modes{KittyKeyboardFlags: KittyDisambiguate}, "\x1b[97;5u"},
		{"enter repeat without flag", Event{Key: KeyEnter, Type: Repeat}, vt.Modes{KittyKeyboardFlags: KittyDisambiguate}, "\r"},
		{"release without kitty", Event{Key: KeyRune, Rune: 'a', Mods: Ctrl, Type: Release}, vt.Modes{}, ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := string(EncodeEvent(tc.ev, tc.modes)); got != tc.want {
				t.Fatalf("EncodeEvent() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestEncodeKittyAlternateAndText covers flags 4 (alternate keys) and 16
// (associated text), including their sub-parameter shapes.
func TestEncodeKittyAlternateAndText(t *testing.T) {
	alt := vt.Modes{KittyKeyboardFlags: KittyReportAllKeys | KittyReportAlternateKeys}
	ctrlAlt := vt.Modes{KittyKeyboardFlags: KittyDisambiguate | KittyReportAlternateKeys}
	allText := vt.Modes{KittyKeyboardFlags: KittyReportAllKeys | KittyReportText}

	tests := []struct {
		name  string
		ev    Event
		modes vt.Modes
		want  string
	}{
		{"shift alternate", Event{Key: KeyRune, Rune: 'A', Mods: Shift}, alt, "\x1b[97:65;2u"},
		{"non-ascii alternate", Event{Key: KeyRune, Rune: 'Å', Mods: Shift}, alt, "\x1b[229:197;2u"},
		{"ctrl shift alternate", Event{Key: KeyRune, Rune: 'A', Mods: Ctrl | Shift}, ctrlAlt, "\x1b[97:65;6u"},
		{"punctuation alternate", Event{Key: KeyRune, Rune: '!', Mods: Shift}, alt, "\x1b[49:33;2u"},
		{"no alternate without shift", Event{Key: KeyRune, Rune: 'a', Mods: Alt}, ctrlAlt, "\x1b[97;3u"},
		{"explicit shifted", Event{Key: KeyRune, Rune: 'a', Mods: Shift, Shifted: 'A'}, alt, "\x1b[97:65;2u"},
		{"base only", Event{Key: KeyRune, Rune: 'a', Mods: Ctrl, Base: 'c'}, ctrlAlt, "\x1b[97::99;5u"},
		{"shifted and base", Event{Key: KeyRune, Rune: 'A', Mods: Shift, Base: 'c'}, alt, "\x1b[97:65:99;2u"},

		{"plain text", Event{Key: KeyRune, Rune: 'a'}, allText, "\x1b[97;;97u"},
		{"shift text", Event{Key: KeyRune, Rune: 'A', Mods: Shift}, allText, "\x1b[97;2;65u"},
		{"ctrl has no text", Event{Key: KeyRune, Rune: 'a', Mods: Ctrl}, allText, "\x1b[97;5u"},
		{"multi rune text", Event{Key: KeyRune, Rune: 'a', Text: "hi"}, allText, "\x1b[97;;104:105u"},
		{"composed text", Event{Key: KeyRune, Rune: 'å', Mods: Alt, Text: "å"}, allText, "\x1b[229;3;229u"},
		{"enter has no text", Event{Key: KeyEnter}, allText, "\x1b[13u"},
		// Flag 16 is an enhancement to flag 8; alone it does nothing.
		{"text flag alone", Event{Key: KeyRune, Rune: 'a'}, vt.Modes{KittyKeyboardFlags: KittyReportText}, ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := string(EncodeEvent(tc.ev, tc.modes)); got != tc.want {
				t.Fatalf("EncodeEvent() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestEncodeProtocolFallbacks pins the precedence and the unchanged legacy
// path: kitty wins over modifyOtherKeys, and neither protocol changes legacy
// output.
func TestEncodeProtocolFallbacks(t *testing.T) {
	both := vt.Modes{ModifyOtherKeys: 2, KittyKeyboardFlags: KittyDisambiguate}

	tests := []struct {
		name  string
		key   Key
		r     rune
		mods  Mods
		modes vt.Modes
		want  string
	}{
		{"kitty wins over modifyOtherKeys", KeyRune, 'a', Ctrl, both, "\x1b[97;5u"},
		{"empty flags are legacy", KeyRune, 'a', Ctrl, vt.Modes{}, "\x01"},
		{"unknown kitty flags are legacy", KeyRune, 'a', Ctrl, vt.Modes{KittyKeyboardFlags: 2}, "\x01"},
		{"super stays local", KeyRune, 'a', Super, vt.Modes{KittyKeyboardFlags: KittyReportAllKeys}, ""},
		{"modifyOtherKeys super stays local", KeyRune, 'a', Ctrl | Super, vt.Modes{ModifyOtherKeys: 2}, ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := string(Encode(tc.key, tc.r, tc.mods, tc.modes)); got != tc.want {
				t.Fatalf("Encode() = %q, want %q", got, tc.want)
			}
		})
	}
}
