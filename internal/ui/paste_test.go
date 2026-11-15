package ui

import (
	"strings"
	"testing"
)

func TestPasteConfirmMessage(t *testing.T) {
	oversized := pasteConfirmMessage(true, false, maxPasteSize, []byte("plain"))
	if !strings.Contains(oversized, "truncated") {
		t.Fatalf("oversized message does not mention truncation: %q", oversized)
	}
	if strings.Contains(oversized, "control characters") {
		t.Fatalf("oversized-only message warns about content: %q", oversized)
	}

	unsafe := pasteConfirmMessage(false, true, maxPasteSize, []byte("a\nb\x1b[31m"))
	if !strings.Contains(unsafe, "multiple lines") {
		t.Fatalf("unsafe message missing warning: %q", unsafe)
	}
	if strings.ContainsRune(unsafe, 0x1b) {
		t.Fatal("unsafe message leaked an escape character into the dialog")
	}

	both := pasteConfirmMessage(true, true, maxPasteSize, []byte("x"))
	if !strings.Contains(both, "truncated") || !strings.Contains(both, "multiple lines") {
		t.Fatalf("combined message = %q", both)
	}

	configured := pasteConfirmMessage(true, false, 8<<20, []byte("x"))
	if !strings.Contains(configured, "8192 KiB") {
		t.Fatalf("configured limit not reported: %q", configured)
	}
}
