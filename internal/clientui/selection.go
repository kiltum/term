package clientui

import (
	"fmt"
	"image"
	"io"
	"log/slog"
	"strings"
	"time"

	"gioui.org/io/clipboard"
	"gioui.org/layout"

	"github.com/kiltum/term/internal/platform"
	"github.com/kiltum/term/internal/policy"
	"github.com/kiltum/term/internal/selection"
	"github.com/kiltum/term/vt"
)

const maxPasteSize = 256 << 20

// docPoint maps a pane-local pixel position to an absolute document cell.
func (p *paneState) docPoint(pt image.Point) selection.Point {
	cw := max(1, p.cellW)
	ch := max(1, p.cellH)
	x := pt.X - p.rect.Min.X
	y := pt.Y - p.rect.Min.Y
	col := x / cw
	row := (p.mirror.ScrollbackLen() - p.scrollOffset) + y/ch
	cols, rows := p.mirror.Size()
	if col < 0 {
		col = 0
	}
	if col >= cols {
		col = cols - 1
	}
	if row < 0 {
		row = 0
	}
	if row >= p.mirror.ScrollbackLen()+rows {
		row = p.mirror.ScrollbackLen() + rows - 1
	}
	return selection.Point{Row: row, Col: col}
}

func (st *clientState) selectionSource(p *paneState) selection.Source {
	return p.mirror.SelectionSource(st.opts.SelectionWordChars)
}

// beginSelection starts a character, word or line selection. A second click
// within the multi-click interval selects a word, a third selects a line.
func (st *clientState) beginSelection(gtx layout.Context, p *paneState, pt image.Point, at time.Duration) {
	if st.selPane != nil && st.selPane != p {
		st.selPane.sel.Clear()
		st.selPane.damage.Full = true
	}
	count := 1
	if st.selPane == p && at-st.lastClick >= 0 && at-st.lastClick < 350*time.Millisecond &&
		abs(pt.X-st.lastClickPos.X) <= 4 && abs(pt.Y-st.lastClickPos.Y) <= 4 {
		count = st.clickCount + 1
	}
	if count > 3 {
		count = 1
	}
	st.selPane = p
	st.clickCount = count
	st.lastClick = at
	st.lastClickPos = pt
	mode := selection.Char
	switch count {
	case 2:
		mode = selection.Word
	case 3:
		mode = selection.Line
	}
	p.sel.Start(st.selectionSource(p), mode, p.docPoint(pt))
	p.selSelecting = true
	p.selMoved = false
	p.damage.Full = true
	_ = gtx
}

// extendSelection grows the active selection while the pointer is dragged.
func (st *clientState) extendSelection(p *paneState, pt image.Point) {
	if p == nil || !p.selSelecting {
		return
	}
	p.sel.Extend(st.selectionSource(p), p.docPoint(pt))
	p.selMoved = true
	p.damage.Full = true
}

// finishSelection ends a drag. A plain click clears the selection; an opted-in
// copy-on-select copies it.
func (st *clientState) finishSelection(gtx layout.Context) {
	p := st.selPane
	if p == nil {
		return
	}
	if p.selSelecting && !p.selMoved && st.clickCount == 1 {
		p.sel.Clear()
	}
	p.selSelecting = false
	p.damage.Full = true
	if st.opts.CopyOnSelect {
		st.copySelection(gtx)
	}
}

// cancelSelection clears the in-progress drag.
func (st *clientState) cancelSelection() {
	if p := st.selPane; p != nil {
		p.selSelecting = false
		p.damage.Full = true
	}
}

// copySelection writes the focused selection as plain text.
func (st *clientState) copySelection(gtx layout.Context) {
	p := st.selPane
	if p == nil || p.sel.Empty() {
		p = st.activePane()
	}
	if p == nil || p.sel.Empty() {
		return
	}
	r := p.sel.Range
	text := selection.Text(r.Anchor, r.Focus, p.sel.Mode, p.mirror.DocumentRow, p.mirror.CellText, p.mirror.Wrapped)
	if text == "" {
		return
	}
	gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(text))})
	if st.opts.ClearOnCopy {
		p.sel.Clear()
		p.damage.Full = true
	}
}

// pasteText sends clipboard text to the focused pane, wrapping it when the
// application enabled bracketed paste. truncated reports that the clipboard was
// larger than the size cap, so the user is told before the tail is dropped.
func (st *clientState) pasteText(gtx layout.Context, text string, truncated bool) {
	p := st.activePane()
	if p == nil || text == "" {
		return
	}
	limit := st.opts.PasteMaxBytes
	if limit <= 0 {
		limit = 1 << 20
	}
	if limit > maxPasteSize {
		limit = maxPasteSize
	}
	data := []byte(text)
	if len(data) > limit {
		data = data[:limit]
		truncated = true
	}
	if st.pasteNeedsConfirm(data, truncated) {
		if st.pasteBusy {
			return
		}
		st.pasteBusy = true
		label := st.opts.SessionLabel
		if label == "" {
			label = "term"
		}
		msg := fmt.Sprintf("Paste %d bytes containing newlines or control characters?", len(data))
		if truncated {
			msg = fmt.Sprintf("Paste the first %d bytes? The clipboard is larger than the paste limit, so the rest will be lost.", len(data))
		}
		go func() {
			ok, _ := platform.Default().Confirm(label+" — paste", msg)
			select {
			case st.pasteCh <- pasteDecision{pane: p.id, data: data, allow: ok}:
			case <-st.done:
			}
			st.frameInvalidate()
		}()
		return
	}
	st.deliverPaste(p, data)
	_ = gtx
}

// pasteNeedsConfirm reports whether a paste must be confirmed. An oversize
// paste always warns: silently dropping bytes would corrupt the input.
func (st *clientState) pasteNeedsConfirm(data []byte, truncated bool) bool {
	return st.opts.PasteWarn && (truncated || policy.PasteNeedsWarningBytes(data))
}

func (st *clientState) deliverPaste(p *paneState, data []byte) {
	if p == nil || len(data) == 0 {
		return
	}
	if p.mirror.Modes().BracketedPaste {
		buf := make([]byte, 0, len(data)+12)
		buf = append(buf, "\x1b[200~"...)
		buf = append(buf, data...)
		buf = append(buf, "\x1b[201~"...)
		data = buf
	}
	st.noteUserInput(p)
	st.sendToPane(p, data)
}

func (st *clientState) pollPasteAsk() {
	select {
	case d := <-st.pasteCh:
		st.pasteBusy = false
		if d.allow {
			st.deliverPaste(st.panes[d.pane], d.data)
		}
	default:
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// linkAt resolves the OSC 8 link under a pane-local pointer position.
func (p *paneState) linkAt(pt image.Point) (vt.Hyperlink, bool) {
	cw := max(1, p.cellW)
	ch := max(1, p.cellH)
	x := pt.X - p.rect.Min.X
	y := pt.Y - p.rect.Min.Y
	col := x / cw
	row := (p.mirror.ScrollbackLen() - p.scrollOffset) + y/ch
	cells := p.mirror.DocumentRow(row)
	if col < 0 || col >= len(cells) {
		return vt.Hyperlink{}, false
	}
	c := cells[col]
	if c.Link == 0 {
		return vt.Hyperlink{}, false
	}
	return p.mirror.Hyperlink(c.Link)
}

// confirmOpen asks before handing a sanitized link to the system opener.
func (st *clientState) confirmOpen(link vt.Hyperlink) {
	label := st.opts.SessionLabel
	if label == "" {
		label = "term"
	}
	go func() {
		ok, err := platform.Default().Confirm(label+" — open link", link.URI)
		if err != nil || !ok {
			return
		}
		if err := platform.Default().OpenURL(link.URI); err != nil {
			slog.Debug("clientui: open link", "err", err)
		}
	}()
}
