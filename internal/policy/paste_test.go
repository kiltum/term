package policy

import "testing"

func TestPasteNeedsWarning(t *testing.T) {
	cases := []struct {
		name string
		text string
		want bool
	}{
		{"empty", "", false},
		{"single line", "hello world", false},
		{"utf8", "héllo 世界 👍", false},
		{"tabs only", "a\tb\t", false},
		{"leading tab", "\tls", false},
		{"multiline", "line1\nline2", true},
		{"trailing newline", "line1\n", true},
		{"carriage return", "line1\rline2", true},
		{"escape", "a\x1bb", true},
		{"bell", "a\x07b", true},
		{"nul", "a\x00b", true},
		{"del", "a\x7fb", true},
	}
	for _, tc := range cases {
		if got := PasteNeedsWarning(tc.text); got != tc.want {
			t.Errorf("%s: PasteNeedsWarning(%q) = %v, want %v", tc.name, tc.text, got, tc.want)
		}
		if got := PasteNeedsWarningBytes([]byte(tc.text)); got != tc.want {
			t.Errorf("%s: PasteNeedsWarningBytes(%q) = %v, want %v", tc.name, tc.text, got, tc.want)
		}
	}
}
