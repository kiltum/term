package ui

import (
	"io"
	"strings"
	"testing"

	"gioui.org/io/transfer"
)

func transferOf(data string) transfer.DataEvent {
	return transfer.DataEvent{
		Type: "application/text",
		Open: func() io.ReadCloser { return io.NopCloser(strings.NewReader(data)) },
	}
}

func TestHandleTransferIgnoresOtherTypes(t *testing.T) {
	a, p, _ := newAppWithPane(t, "cat")
	a.pendingPastePane = p
	a.handleTransfer(transfer.DataEvent{Type: "text/plain"})
	if a.pendingPastePane != p {
		t.Fatal("non-text transfer cleared the paste target")
	}
	if a.hasPendingPaste {
		t.Fatal("non-text transfer queued a paste")
	}
}

func TestHandleTransferNilReader(t *testing.T) {
	a, p, _ := newAppWithPane(t, "cat")
	a.pendingPastePane = p
	a.handleTransfer(transfer.DataEvent{
		Type: "application/text",
		Open: func() io.ReadCloser { return nil },
	})
	if a.pendingPastePane != nil {
		t.Fatalf("nil reader left target pane %p", a.pendingPastePane)
	}
}

func TestHandleTransferWritesPaste(t *testing.T) {
	a, p, s := newAppWithPane(t, "cat -v")
	a.opts.PasteWarn = false
	a.pendingPastePane = p
	a.handleTransfer(transferOf("hello"))
	if a.pendingPastePane != nil {
		t.Fatal("completed paste kept its target pane")
	}
	waitScreen(t, s, "hello")
}

// A paste with control characters or newlines asks first; accepting sends the
// original bytes.
func TestHandleTransferAsksForUnsafePaste(t *testing.T) {
	a, p, s := newAppWithPane(t, "cat -v")
	a.opts.PasteWarn = true
	a.opts.SessionLabel = "term"
	a.pendingPastePane = p
	a.handleTransfer(transferOf("a\nb"))
	if !a.hasPendingPaste || !a.confirmBusy {
		t.Fatalf("unsafe paste did not ask: pending=%v busy=%v", a.hasPendingPaste, a.confirmBusy)
	}
	waitFor(t, "paste confirmation", func() bool {
		a.pollConfirmations()
		return !a.hasPendingPaste
	})
	if a.pendingPaste != nil || a.hasPendingPaste || a.pendingPastePane != nil {
		t.Fatal("confirmed paste left pending state")
	}
	waitScreen(t, s, "b")
}

// An oversized clipboard is truncated only after an explicit confirmation.
func TestHandleTransferTruncatesOversizedPaste(t *testing.T) {
	a, p, s := newAppWithPane(t, "cat -v")
	a.maxPaste = 2
	a.opts.PasteWarn = false
	a.pendingPastePane = p
	a.handleTransfer(transferOf("abcdef"))
	if !a.hasPendingPaste {
		t.Fatal("oversized paste was sent without asking")
	}
	waitFor(t, "oversized paste confirmation", func() bool {
		a.pollConfirmations()
		return !a.hasPendingPaste
	})
	waitScreen(t, s, "ab")
}

// A confirmation cannot open while another dialog is busy; the paste is
// dropped rather than left pending.
func TestHandleTransferDroppedWhenConfirmationBusy(t *testing.T) {
	a, p, _ := newAppWithPane(t, "cat")
	a.opts.PasteWarn = true
	a.confirmBusy = true
	a.pendingPastePane = p
	a.handleTransfer(transferOf("a\nb"))
	if a.hasPendingPaste || a.pendingPaste != nil || a.pendingPastePane != nil {
		t.Fatalf("busy dialog left paste state: pending=%v target=%p", a.hasPendingPaste, a.pendingPastePane)
	}
}
