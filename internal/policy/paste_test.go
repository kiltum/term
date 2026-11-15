package policy

import "testing"

func TestPasteNeedsWarning(t *testing.T) {
	cases := []struct {
		name      string
		text      string
		bracketed bool
		want      bool
	}{
		{"empty", "", false, false},
		{"single line", "hello world", false, false},
		{"utf8", "héllo 世界 👍", false, false},
		{"tabs only", "a\tb\t", false, false},
		{"leading tab", "\tls", false, false},
		{"multiline", "line1\nline2", false, true},
		{"trailing newline", "line1\n", false, true},
		{"carriage return", "line1\rline2", false, true},
		{"escape", "a\x1bb", false, true},
		{"bell", "a\x07b", false, true},
		{"nul", "a\x00b", false, true},
		{"del", "a\x7fb", false, true},
		{"bracketed safe", "hello world", true, false},
		{"bracketed multiline", "line1\nline2", true, true},
		{"bracketed escape", "a\x1bb", true, true},
	}
	for _, tc := range cases {
		if got := PasteNeedsWarning(tc.text, tc.bracketed); got != tc.want {
			t.Errorf("%s: PasteNeedsWarning(%q, %v) = %v, want %v", tc.name, tc.text, tc.bracketed, got, tc.want)
		}
		if got := PasteNeedsWarningBytes([]byte(tc.text), tc.bracketed); got != tc.want {
			t.Errorf("%s: PasteNeedsWarningBytes(%q, %v) = %v, want %v", tc.name, tc.text, tc.bracketed, got, tc.want)
		}
	}
}
