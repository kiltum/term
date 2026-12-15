package vt

import "testing"

func TestArabicLetterMarkIsZeroWidth(t *testing.T) {
	if w := runeWidth(0x061c); w != 0 {
		t.Fatalf("runeWidth(ALM) = %d, want 0", w)
	}
	s := New(5, 1)
	s.Write([]byte("a\u061cb"))
	if s.Row(0)[1].Rune != 'b' {
		t.Fatalf("cursor advanced over ALM: row = %+v", s.Row(0))
	}
}
