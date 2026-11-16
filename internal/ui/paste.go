package ui

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"gioui.org/io/transfer"

	"github.com/kiltum/term/internal/input"
	"github.com/kiltum/term/internal/platform"
	"github.com/kiltum/term/internal/policy"
	"github.com/kiltum/term/internal/session"
	"github.com/kiltum/term/vt"
)

type confirmKind uint8

const (
	confirmClipboard confirmKind = iota
	confirmPaste
	confirmOpenURL
)

type confirmResult struct {
	kind confirmKind
	ok   bool
}

func (a *appState) handleTransfer(ev transfer.DataEvent) {
	if ev.Type != "application/text" {
		return
	}
	// The paste action recorded its target pane before the clipboard read
	// started. A transfer with no target, or a target that has since been
	// closed, is dropped rather than delivered to whichever pane is focused
	// now.
	target := a.pendingPastePane
	if target == nil {
		return
	}
	rc := ev.Open()
	if rc == nil {
		a.pendingPastePane = nil
		return
	}
	defer func() {
		_ = rc.Close()
	}()
	limit := a.maxPaste
	if limit <= 0 {
		limit = maxPasteSize
	}
	data, err := io.ReadAll(io.LimitReader(rc, int64(limit)+1))
	if err != nil {
		slog.Debug("clipboard read", "err", err)
		a.pendingPastePane = nil
		return
	}
	oversized := len(data) > limit
	if oversized {
		data = data[:limit]
	}
	if !a.paneLive(target) {
		slog.Debug("paste dropped: target pane is gone")
		a.pendingPastePane = nil
		return
	}
	bracketed := target.sess.Modes().BracketedPaste
	needsWarn := a.opts.PasteWarn && policy.PasteNeedsWarningBytes(data)
	// A silently trimmed paste would deliver a well-formed but corrupted
	// payload (and still close the bracketed-paste bracket), so an oversized
	// clipboard always asks before sending the truncated prefix.
	if oversized || needsWarn {
		if a.hasPendingPaste {
			slog.Debug("paste dropped: another paste confirmation is open")
			a.pendingPastePane = nil
			return
		}
		a.pendingPaste = data
		a.hasPendingPaste = true
		if !a.askConfirm(confirmPaste, a.opts.SessionLabel+" — paste", pasteConfirmMessage(oversized, needsWarn, limit, data)) {
			a.pendingPaste = nil
			a.hasPendingPaste = false
			a.pendingPastePane = nil
		}
		return
	}
	a.writePasteTo(target, data, bracketed)
	a.pendingPastePane = nil
}

// paneLive reports whether p is still one of the window's panes and its
// session has not been closed.
func (a *appState) paneLive(p *paneState) bool {
	if p == nil || p.sess == nil || p.userClosed {
		return false
	}
	for _, cand := range a.allPanes() {
		if cand == p {
			return true
		}
	}
	return false
}

// pasteChunk is the largest slice handed to the session's bounded PTY writer.
// A larger paste streams in chunks with backpressure instead of being dropped
// by the queue's size cap.
const pasteChunk = 256 << 10

// writePasteTo sends clipboard text to p's child. Small pastes use the normal
// non-blocking path; a large paste is streamed from a goroutine so a slow child
// cannot stall the event loop or lose the payload to ErrWriteQueueFull.
func (a *appState) writePasteTo(p *paneState, data []byte, bracketed bool) {
	if p == nil || p.sess == nil {
		return
	}
	payload := input.EncodePasteBytes(data, bracketed)
	sess := p.sess
	p.sel.Clear()
	if p.scrollOffset != 0 {
		p.scrollOffset = 0
		p.viewportDirty = true
	}
	if len(payload) <= pasteChunk {
		// Fast path when no large paste is streaming. If one is, queue behind
		// it so the two payloads cannot interleave.
		if a.pasteMu.TryLock() {
			if err := sess.Write(payload); err != nil {
				slog.Debug("paste write", "err", err)
			}
			a.pasteMu.Unlock()
			return
		}
	}
	go a.streamWrite(sess, payload)
}

func (a *appState) streamWrite(sess *session.Session, data []byte) {
	a.pasteMu.Lock()
	defer a.pasteMu.Unlock()
	for len(data) > 0 {
		n := min(len(data), pasteChunk)
		err := sess.Write(data[:n])
		switch {
		case err == nil:
			data = data[n:]
		case errors.Is(err, session.ErrWriteQueueFull):
			select {
			case <-a.closed:
				return
			case <-time.After(2 * time.Millisecond):
			}
		default:
			slog.Debug("paste write", "err", err)
			return
		}
	}
}

// pasteConfirmMessage explains why a paste needs confirmation. An oversized
// paste is always announced, because the sent payload is truncated; unsafe
// content additionally shows a sanitized excerpt.
func pasteConfirmMessage(oversized, unsafe bool, limit int, text []byte) string {
	var message strings.Builder
	if oversized {
		fmt.Fprintf(&message, "The pasted text is larger than %d KiB and will be truncated to that limit.\n\n",
			limit>>10)
	}
	if unsafe {
		message.WriteString("The pasted text contains multiple lines or control characters.\n\n")
	}
	message.WriteString("Send it to the terminal?")
	if unsafe {
		message.WriteString("\n\n")
		// SanitizeText only reads enough for its rune cap; bound the string
		// conversion so a huge paste does not copy just to show an excerpt.
		excerpt := text
		if len(excerpt) > 800 {
			excerpt = excerpt[:800]
		}
		message.WriteString(policy.SanitizeText(string(excerpt), 200))
	}
	return message.String()
}

// handleClipboardEvent applies the OSC 52 write policy. Queries are ignored:
// the core already denied them.
func (a *appState) handleClipboardEvent(ev vt.Event) {
	if ev.Query {
		return
	}
	text, err := policy.DecodeClipboard(ev.Data)
	if err != nil {
		slog.Debug("osc52 decode", "err", err)
		return
	}
	switch policy.Decide(a.opts.ClipboardOSC52, len(text)) {
	case policy.ActionAllow:
		a.clipboardWrite = text
		a.hasClipboardWrite = true
	case policy.ActionAsk:
		if a.confirmBusy || a.hasPendingClipboard {
			slog.Debug("osc52 dropped: a confirmation is already open")
			return
		}
		a.pendingClipboard = text
		a.hasPendingClipboard = true
		message := fmt.Sprintf("An application wants to write %d bytes to the clipboard. Allow?", len(text))
		if len(text) == 0 {
			message = "An application wants to clear the clipboard. Allow?"
		}
		if !a.askConfirm(confirmClipboard, a.opts.SessionLabel+" — clipboard", message) {
			a.pendingClipboard = ""
			a.hasPendingClipboard = false
		}
	case policy.ActionDeny:
		slog.Debug("osc52 denied")
	}
}

// askConfirm opens a platform confirmation off the event loop. It returns false
// without asking when another dialog is already open.
func (a *appState) askConfirm(kind confirmKind, title, message string) bool {
	if a.confirmBusy {
		return false
	}
	a.confirmBusy = true
	go func() {
		ok, err := a.sys.Confirm(title, message)
		if err != nil {
			slog.Debug("confirm", "err", err)
			if errors.Is(err, platform.ErrUnsupported) && a.unsupportedLogged.CompareAndSwap(false, true) {
				slog.Warn("confirmation dialogs are not available on this platform")
			}
		}
		select {
		case a.confirmCh <- confirmResult{kind: kind, ok: err == nil && ok}:
		case <-a.closed:
			return
		}
		a.frameInvalidate()
	}()
	return true
}

// pollConfirmations applies results delivered by askConfirm. It runs in the
// frame goroutine; clipboard writes are executed by the frame.
func (a *appState) pollConfirmations() {
	for {
		select {
		case res := <-a.confirmCh:
			a.confirmBusy = false
			switch res.kind {
			case confirmClipboard:
				if res.ok {
					a.clipboardWrite = a.pendingClipboard
					a.hasClipboardWrite = true
				}
				a.pendingClipboard = ""
				a.hasPendingClipboard = false
			case confirmPaste:
				target := a.pendingPastePane
				if res.ok && a.hasPendingPaste && a.paneLive(target) {
					a.writePasteTo(target, a.pendingPaste, target.sess.Modes().BracketedPaste)
				}
				a.pendingPaste = nil
				a.hasPendingPaste = false
				a.pendingPastePane = nil
			case confirmOpenURL:
				if res.ok && a.hasPendingOpenURL {
					url := a.pendingOpenURL
					a.runEffect("open-url", func() error { return a.sys.OpenURL(url) })
				}
				a.pendingOpenURL = ""
				a.hasPendingOpenURL = false
			}
		default:
			return
		}
	}
}
