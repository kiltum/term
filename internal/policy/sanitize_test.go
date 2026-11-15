package policy

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSanitizeTextStripsControls(t *testing.T) {
	in := "a\x1b[31mred\x07b\x00c\x7fd\u0085e"
	want := "a[31mredbcde"
	if got := SanitizeText(in, 0); got != want {
		t.Fatalf("SanitizeText = %q, want %q", got, want)
	}
}

func TestSanitizeTextStripsBidi(t *testing.T) {
	in := "abc\u202edef\u200fghi\u061cjkl"
	want := "abcdefghijkl"
	if got := SanitizeText(in, 0); got != want {
		t.Fatalf("SanitizeText = %q, want %q", got, want)
	}
}

func TestSanitizeTextKeepsValidUTF8(t *testing.T) {
	in := "héllo 世界 👍🏽 é"
	if got := SanitizeText(in, 0); got != in {
		t.Fatalf("SanitizeText = %q, want %q", got, in)
	}
}

func TestSanitizeTextCapsRunes(t *testing.T) {
	in := strings.Repeat("é", 10) // 20 bytes, 10 runes
	got := SanitizeText(in, 5)
	if utf8.RuneCountInString(got) != 5 {
		t.Fatalf("rune count = %d, want 5", utf8.RuneCountInString(got))
	}
	if got != "ééééé" {
		t.Fatalf("SanitizeText = %q", got)
	}
}

func TestSanitizeTextDefaultCap(t *testing.T) {
	in := strings.Repeat("a", DefaultMaxRunes+10)
	got := SanitizeText(in, 0)
	if n := utf8.RuneCountInString(got); n != DefaultMaxRunes {
		t.Fatalf("rune count = %d, want %d", n, DefaultMaxRunes)
	}
}

func TestSanitizeTextInvalidUTF8(t *testing.T) {
	if got := SanitizeText("\xff", 0); got != "�" {
		t.Fatalf("SanitizeText = %q, want replacement rune", got)
	}
}

func TestSanitizeTextEmpty(t *testing.T) {
	if got := SanitizeText("", 0); got != "" {
		t.Fatalf("SanitizeText(\"\") = %q", got)
	}
}
