package vt

import "testing"

// TestParserCANAndSUBAbortStrings pins the CAN/SUB abort path: a partial OSC
// or DCS string must be discarded, not dispatched, and the parser returns to
// ground state.
func TestParserCANAndSUBAbortStrings(t *testing.T) {
	tm := newTerm(20, 5)
	tm.write("\x1b]2;partial title\x18next")
	if got := tm.s.Title(); got != "" {
		t.Fatalf("title after CAN = %q, want empty (string aborted)", got)
	}
	tm.write("\x1b]2;other title\x1anext2")
	if got := tm.s.Title(); got != "" {
		t.Fatalf("title after SUB = %q, want empty (string aborted)", got)
	}
	// The parser is back in ground state: the following text prints normally.
	if got := tm.line(0); got != "nextnext2" {
		t.Fatalf("line after aborts = %q, want %q", got, "nextnext2")
	}

	// A DCS string is aborted the same way and never reaches its terminator
	// handler.
	tm2 := newTerm(20, 5)
	tm2.write("\x1bPq#\x18\x1b\\")
	if got := tm2.s.Write([]byte("ok")); string(got) != "" {
		t.Fatalf("DCS abort produced a reply: %q", got)
	}
}
