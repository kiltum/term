package clientui

import (
	"fmt"
	"image"
	"io"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"gioui.org/io/clipboard"
	"gioui.org/layout"
	"gioui.org/op"

	"github.com/kiltum/term/internal/input"
	"github.com/kiltum/term/internal/platform"
	"github.com/kiltum/term/internal/policy"
	"github.com/kiltum/term/internal/selection"
	"github.com/kiltum/term/vt"
)

const (
	maxPasteSize = 256 << 20
	// selectionScrollInterval paces auto-scroll while a drag is held beyond
	// the pane. One step moves at least one row, more when the pointer is
	// farther outside.
	selectionScrollInterval = 40 * time.Millisecond
	selectionScrollMaxLines = 10
)

// docPoint maps a pane-local pixel position to an absolute document cell.
func (p *paneState) docPoint(pt image.Point) selection.Point {
	cw := max(1, p.cellW)
	ch := max(1, p.cellH)
	x := pt.X - p.rect.Min.X
	y := pt.Y - p.rect.Min.Y
	col := x / cw
	cols, rows := p.mirror.Size()
	top := p.mirror.ScrollbackLen() - p.scrollOffset
	if top < 0 {
		top = 0
	}
	row := top + y/ch
	if col < 0 {
		col = 0
	}
	if col >= cols {
		col = cols - 1
	}
	// A drag outside the pane extends to the edge of what is visible, not to
	// the start or end of the whole document. Auto-scroll moves that edge.
	if row < top {
		row = top
	}
	if maxRow := top + rows - 1; row > maxRow {
		row = maxRow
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
	st.stopSelectionScroll()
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

// selectionAutoScroll returns the viewport direction and line count for a
// pointer outside the pane. Positive direction scrolls toward older content.
func selectionAutoScroll(p *paneState, pt image.Point) (dir, lines int) {
	if p == nil {
		return 0, 0
	}
	// Include the first/last row so dragging to the window edge works even
	// when the pointer cannot leave the window.
	edge := max(1, p.cellH)
	switch {
	case pt.Y < p.rect.Min.Y+edge:
		dir = 1
		if d := p.rect.Min.Y - pt.Y; d > 0 {
			lines = 1 + d/edge
		} else {
			lines = 1
		}
	case pt.Y >= p.rect.Max.Y-edge:
		dir = -1
		if d := pt.Y - p.rect.Max.Y; d > 0 {
			lines = 1 + d/edge
		} else {
			lines = 1
		}
	default:
		return 0, 0
	}
	return dir, min(lines, selectionScrollMaxLines)
}

func (st *clientState) stopSelectionScroll() {
	st.selAutoDir = 0
	st.selAutoNext = time.Time{}
}

// updateSelectionScroll records where the drag is and whether it asks the
// viewport to follow.
func (st *clientState) updateSelectionScroll(gtx layout.Context, p *paneState, pt image.Point) {
	st.selAutoPos = pt
	dir, _ := selectionAutoScroll(p, pt)
	if dir == 0 {
		st.stopSelectionScroll()
		return
	}
	if dir != st.selAutoDir {
		st.selAutoNext = gtx.Now
	}
	st.selAutoDir = dir
}

// pollSelectionScroll advances a held drag that is outside the pane. It runs
// on the event loop once per frame and asks for another frame while active.
func (st *clientState) pollSelectionScroll(gtx layout.Context) {
	p := st.selPane
	if p == nil || !p.selSelecting {
		st.stopSelectionScroll()
		return
	}
	if st.selAutoDir == 0 {
		return
	}
	if !gtx.Now.Before(st.selAutoNext) {
		dir, lines := selectionAutoScroll(p, st.selAutoPos)
		if dir == 0 {
			st.stopSelectionScroll()
			return
		}
		st.selAutoDir = dir
		before := p.scrollOffset
		st.scrollPane(p, dir*lines)
		st.extendSelection(p, st.selAutoPos)
		if p.scrollOffset == before {
			// The document ends here. Stay put until the pointer moves again.
			st.stopSelectionScroll()
			return
		}
		st.selAutoNext = gtx.Now.Add(selectionScrollInterval)
	}
	gtx.Execute(op.InvalidateCmd{At: st.selAutoNext})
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
	st.stopSelectionScroll()
	p.damage.Full = true
	if st.opts.CopyOnSelect {
		st.copySelection(gtx)
	}
}

// clearSelectionState drops the active selection when the view switches away
// from its pane, so copy and drag never target a hidden or retired pane.
func (st *clientState) clearSelectionState() {
	if p := st.selPane; p != nil {
		p.sel.Clear()
		p.selSelecting = false
		p.damage.Full = true
	}
	st.stopSelectionScroll()
	st.selPane = nil
}

// cancelSelection clears the in-progress drag.
func (st *clientState) cancelSelection() {
	if p := st.selPane; p != nil {
		p.selSelecting = false
		st.stopSelectionScroll()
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
// pasteMaxWireChunk keeps each PaneInput frame comfortably under the 36 MiB
// wire frame cap. Chunks are delivered in order, so the PTY sees one stream.
const pasteMaxWireChunk = input.MaxChunkSize

// truncateUTF8 cuts data to at most limit bytes without splitting a UTF-8
// rune, so a capped paste cannot glue the bracketed-paste end marker onto a
// broken character.
func truncateUTF8(data []byte, limit int) []byte {
	if len(data) <= limit {
		return data
	}
	data = data[:limit]
	for len(data) > 0 {
		r, size := utf8.DecodeLastRune(data)
		if r != utf8.RuneError || size > 1 {
			break // last rune is complete
		}
		data = data[:len(data)-1] // drop the incomplete tail byte by byte
	}
	return data
}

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
		truncated = true
		data = truncateUTF8(data, limit)
	}
	st.deliverPaste(p, data, truncated)
	_ = gtx
}

// deliverPaste writes paste bytes to the pane in bounded chunks. A paste
// larger than one frame must not be dropped silently: the connection writer
// serializes frames in order, so the child sees a single stream.
func (st *clientState) deliverPaste(p *paneState, data []byte, truncated bool) {
	if p == nil || len(data) == 0 {
		return
	}
	if st.pasteNeedsConfirm(data, truncated) {
		st.queuePasteAsk(p, data, truncated)
		return
	}
	st.writePaste(p, data)
}

func (st *clientState) writePaste(p *paneState, data []byte) {
	for _, target := range st.inputTargets(p) {
		bracketed := target.mirror.Modes().BracketedPaste
		for _, chunk := range input.PasteChunks(data, bracketed, pasteMaxWireChunk) {
			st.noteUserInput(target)
			st.sendToPane(target, chunk)
		}
	}
}

// queuePasteAsk remembers the newest unconfirmed paste and shows one confirm
// dialog at a time; a second paste while a dialog is open replaces the older
// pending ask instead of being discarded.
func (st *clientState) queuePasteAsk(p *paneState, data []byte, truncated bool) {
	st.pasteAsk = &pasteAsk{pane: p.id, data: data, truncated: truncated}
	if st.pasteBusy {
		return
	}
	st.startPasteAsk()
}

func (st *clientState) startPasteAsk() {
	ask := st.pasteAsk
	if ask == nil {
		return
	}
	st.pasteBusy = true
	st.pasteAsk = nil
	label := st.opts.SessionLabel
	if label == "" {
		label = "term"
	}
	msg := fmt.Sprintf("Paste %d bytes containing newlines or control characters?", len(ask.data))
	if ask.truncated {
		msg = fmt.Sprintf("Paste the first %d bytes? The clipboard is larger than the paste limit, so the rest will be lost.", len(ask.data))
	}
	go func() {
		ok, _ := platform.Default().Confirm(label+" — paste", msg)
		select {
		case st.pasteCh <- pasteDecision{pane: ask.pane, data: ask.data, allow: ok}:
		case <-st.done:
		}
		st.frameInvalidate()
	}()
}

// pollPasteAsk applies a finished paste decision and, when another paste was
// queued while the dialog was open, starts its dialog next.
func (st *clientState) pollPasteAsk() {
	select {
	case d := <-st.pasteCh:
		st.pasteBusy = false
		if d.allow {
			if p := st.panes[d.pane]; p != nil {
				st.writePaste(p, d.data)
			}
		}
		if st.pasteAsk != nil {
			st.startPasteAsk()
		}
	default:
	}
}

// pasteNeedsConfirm reports whether a paste must be confirmed. An oversize
// paste always warns: silently dropping bytes would corrupt the input.
func (st *clientState) pasteNeedsConfirm(data []byte, truncated bool) bool {
	return truncated || (st.opts.PasteWarn && policy.PasteNeedsWarningBytes(data))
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
