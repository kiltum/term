package clientui

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"io"
	"time"

	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"

	"github.com/kiltum/term/internal/keybind"
	"github.com/kiltum/term/internal/search"
)

// searchPasteTimeout bounds how long a find-bar clipboard read without a
// DataEvent (no clipboard on Wayland, or a failed read) can swallow the next
// terminal paste.
const searchPasteTimeout = 2 * time.Second

// searchOverlay is the in-window find bar. It owns the query text and its
// editing state; the pane owns the match results and the scroll position.
type searchOverlay struct {
	pane          *paneState
	text          []rune
	cursor        int
	caseSensitive bool
	screenOnly    bool
	pending       bool
	deadline      time.Time

	// Rectangles are panel-local and refreshed by drawSearchOverlay.
	panel    image.Rectangle
	field    image.Rectangle
	prev     image.Rectangle
	next     image.Rectangle
	caseBox  image.Rectangle
	scopeBox image.Rectangle
	closeBox image.Rectangle
	// fieldStart is the first visible rune when a long query is scrolled.
	fieldStart int
	facePx     int
}

func (o *searchOverlay) clearHitRects() {
	o.panel = image.Rectangle{}
	o.field = image.Rectangle{}
	o.prev = image.Rectangle{}
	o.next = image.Rectangle{}
	o.caseBox = image.Rectangle{}
	o.scopeBox = image.Rectangle{}
	o.closeBox = image.Rectangle{}
}

func (st *clientState) toggleSearch() {
	if st.search != nil {
		st.closeSearchOverlay()
		return
	}
	st.openSearchOverlay()
}

func (st *clientState) openSearchOverlay() {
	if st.conn == nil {
		return
	}
	p := st.activePane()
	if p == nil {
		return
	}
	o := &searchOverlay{
		pane:       p,
		text:       []rune(p.searchQuery),
		screenOnly: p.searchScreenOnly,
	}
	o.cursor = len(o.text)
	o.caseSensitive = st.opts.SearchCase == "sensitive"
	st.search = o
	if len(o.text) > 0 {
		st.runOverlaySearch()
	}
	st.invalidate()
}

func (st *clientState) closeSearchOverlay() {
	o := st.search
	if o == nil {
		return
	}
	st.search = nil
	st.clearSearchPane(o.pane)
	st.invalidate()
}

func (st *clientState) pollSearchOverlay(gtx layout.Context) {
	o := st.search
	if o == nil {
		return
	}
	if o.pane != st.activePane() || st.panes[o.pane.id] != o.pane {
		st.closeSearchOverlay()
		return
	}
	if o.pending {
		if !gtx.Now.Before(o.deadline) {
			o.pending = false
			st.runOverlaySearch()
		} else {
			gtx.Execute(op.InvalidateCmd{At: o.deadline})
		}
	}
	if p := o.pane; p.searchLoading || p.searchComputing {
		if p.searchDeadline.IsZero() {
			p.searchDeadline = gtx.Now.Add(searchTimeout)
		}
		if !gtx.Now.Before(p.searchDeadline) {
			wasLoading := p.searchLoading
			p.searchLoading = false
			p.searchRequested = historyNone
			p.searchDeadline = time.Time{}
			if p.searchComputing {
				p.searchComputing = false
				if p.searchCancel != nil {
					p.searchCancel.Store(true)
					p.searchCancel = nil
				}
			}
			st.invalidate()
			if wasLoading && p.searchQuery != "" {
				// Fall back to already loaded history plus the live screen
				// instead of leaving the query stuck at 0/0.
				st.finishSearch(p)
			}
		} else {
			gtx.Execute(op.InvalidateCmd{At: p.searchDeadline})
		}
	}
}

// reconcileSearchOverlay restarts an open find query after a full snapshot or
// scrollback eviction clears its pane matches.
func (st *clientState) reconcileSearchOverlay(p *paneState) {
	o := st.search
	if o == nil || o.pane != p || p != st.activePane() {
		return
	}
	if len(o.text) == 0 {
		st.clearSearchPane(p)
		return
	}
	// Evictions can happen on every output frame while a search is open.
	// Debounce the restart so a stream at scrollback capacity does not reset
	// the search before its pages load; once output settles it starts again.
	o.pending = true
	o.deadline = time.Now().Add(120 * time.Millisecond)
	st.invalidate()
}

func (st *clientState) runOverlaySearch() {
	o := st.search
	if o == nil {
		return
	}
	mode := search.CaseInsensitive
	if o.caseSensitive {
		mode = search.CaseSensitive
	}
	st.beginSearch(string(o.text), mode, o.screenOnly)
}

func (st *clientState) searchEdited(gtx layout.Context) {
	o := st.search
	if o == nil {
		return
	}
	// Invalidate in-flight pages and off-loop scans immediately so an older
	// result cannot be installed during the debounce window.
	if p := o.pane; p != nil {
		p.searchGen++
		if p.searchCancel != nil {
			p.searchCancel.Store(true)
			p.searchCancel = nil
		}
		p.searchComputing = false
		p.searchLoading = false
		p.searchRequested = historyNone
		p.searchDeadline = time.Time{}
	}
	if len(o.text) == 0 {
		o.pending = false
		st.runOverlaySearch()
		return
	}
	o.deadline = gtx.Now.Add(120 * time.Millisecond)
	o.pending = true
	gtx.Execute(op.InvalidateCmd{At: o.deadline})
	st.invalidate()
}

// processSearchOverlayEvents consumes input while the find bar is open so
// typing never reaches the shell.
func (st *clientState) processSearchOverlayEvents(gtx layout.Context, filters []event.Filter) {
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		switch ev := ev.(type) {
		case key.FocusEvent:
			st.setFocused(ev.Focus)
		case key.EditEvent:
			o := st.search
			if o == nil {
				return
			}
			insertSearchText(o, []rune(ev.Text))
			st.searchEdited(gtx)
		case key.Event:
			if ev.State != key.Press {
				continue
			}
			st.handleSearchKeyEvent(gtx, ev)
		case transfer.DataEvent:
			if !st.searchPastePending || time.Now().After(st.searchPasteDeadline) {
				st.searchPastePending = false
				continue
			}
			if ev.Type != "application/text" {
				continue
			}
			rc := ev.Open()
			if rc == nil {
				continue
			}
			data, err := io.ReadAll(io.LimitReader(rc, 1<<20))
			_ = rc.Close()
			st.searchPastePending = false
			if err != nil || len(data) == 0 {
				continue
			}
			o := st.search
			if o == nil {
				return
			}
			insertSearchText(o, []rune(string(data)))
			st.searchEdited(gtx)
		case pointer.Event:
			st.handleSearchPointer(ev)
		}
	}
}

// handleSearchKeyEvent routes a key event while the find bar is open. Search
// bindings work for any modifier set; unrelated Command shortcuts still reach
// the window, while Ctrl/Alt chords never fall through to the shell.
func (st *clientState) handleSearchKeyEvent(gtx layout.Context, ev key.Event) {
	if ev.State != key.Press {
		return
	}
	if action, ok := st.lookupBinding(ev); ok {
		switch action { //nolint:exhaustive // only search actions stay in the bar
		case keybind.ActionSearch:
			st.closeSearchOverlay()
			return
		case keybind.ActionSearchNext:
			st.searchNext(1)
			return
		case keybind.ActionSearchPrev:
			st.searchNext(-1)
			return
		case keybind.ActionPaste:
			if ev.Modifiers.Contain(key.ModCommand) || ev.Modifiers.Contain(key.ModCtrl) {
				st.searchPastePending = true
				st.searchPasteDeadline = time.Now().Add(searchPasteTimeout)
				gtx.Execute(clipboard.ReadCmd{Tag: st.tag})
				return
			}
		case keybind.ActionCopy:
			if ev.Modifiers.Contain(key.ModCommand) || ev.Modifiers.Contain(key.ModCtrl) {
				return
			}
		default:
			if ev.Modifiers.Contain(key.ModCommand) {
				st.closeSearchOverlay()
				var held *key.EditEvent
				claim := false
				st.handleKey(gtx, ev, &held, &claim)
				return
			}
		}
	} else if ev.Modifiers.Contain(key.ModCommand) {
		st.closeSearchOverlay()
		var held *key.EditEvent
		claim := false
		st.handleKey(gtx, ev, &held, &claim)
		return
	}
	st.handleSearchKey(gtx, ev)
}

func (st *clientState) handleSearchKey(gtx layout.Context, ev key.Event) {
	o := st.search
	if o == nil {
		return
	}
	switch ev.Name { //nolint:exhaustive // unhandled keys are editing no-ops
	case key.NameEscape:
		st.closeSearchOverlay()
	case key.NameReturn, key.NameEnter:
		if ev.Modifiers.Contain(key.ModShift) {
			st.searchNext(-1)
		} else {
			st.searchNext(1)
		}
	case key.NameUpArrow:
		st.searchNext(-1)
	case key.NameDownArrow:
		st.searchNext(1)
	case key.NameLeftArrow:
		if o.cursor > 0 {
			o.cursor--
			st.invalidate()
		}
	case key.NameRightArrow:
		if o.cursor < len(o.text) {
			o.cursor++
			st.invalidate()
		}
	case key.NameHome:
		o.cursor = 0
		st.invalidate()
	case key.NameEnd:
		o.cursor = len(o.text)
		st.invalidate()
	case key.NameDeleteBackward:
		if o.cursor > 0 {
			o.text = append(o.text[:o.cursor-1], o.text[o.cursor:]...)
			o.cursor--
			st.searchEdited(gtx)
		}
	case key.NameDeleteForward:
		if o.cursor < len(o.text) {
			o.text = append(o.text[:o.cursor], o.text[o.cursor+1:]...)
			st.searchEdited(gtx)
		}
	default:
		// Text arrives through key.EditEvent; a printable key.Event is the
		// same keystroke and must not be inserted twice.
	}
}

func insertSearchText(o *searchOverlay, text []rune) {
	insert := text[:0]
	for _, r := range text {
		if r >= 0x20 && r != 0x7f {
			insert = append(insert, r)
		}
	}
	if len(insert) == 0 {
		return
	}
	o.text = append(o.text, make([]rune, len(insert))...)
	copy(o.text[o.cursor+len(insert):], o.text[o.cursor:])
	copy(o.text[o.cursor:], insert)
	o.cursor += len(insert)
}

func (st *clientState) handleSearchPointer(ev pointer.Event) {
	o := st.search
	if o == nil || ev.Kind != pointer.Press || !ev.Buttons.Contain(pointer.ButtonPrimary) {
		return
	}
	pt := image.Pt(int(ev.Position.X), int(ev.Position.Y))
	if o.panel.Empty() {
		return
	}
	if !pt.In(o.panel) {
		st.closeSearchOverlay()
		return
	}
	pt = pt.Sub(o.panel.Min)
	switch {
	case pt.In(o.closeBox):
		st.closeSearchOverlay()
	case pt.In(o.prev):
		st.searchNext(-1)
	case pt.In(o.next):
		st.searchNext(1)
	case pt.In(o.caseBox):
		o.caseSensitive = !o.caseSensitive
		o.pending = false
		st.runOverlaySearch()
	case pt.In(o.scopeBox):
		o.screenOnly = !o.screenOnly
		o.pending = false
		st.runOverlaySearch()
	case pt.In(o.field):
		if face := st.ensurePreviewFace(o.facePx); face != nil {
			o.cursor = searchCursorAt(face, o, pt.X-o.field.Min.X-8)
			st.invalidate()
		}
	}
}

func searchCursorAt(face font.Face, o *searchOverlay, x int) int {
	if x <= 0 {
		return 0
	}
	offset := 0
	if o.fieldStart > 0 && o.fieldStart <= len(o.text) {
		offset = font.MeasureString(face, string(o.text[:o.fieldStart])).Ceil()
	}
	x += offset
	prev := 0
	for i := 1; i <= len(o.text); i++ {
		w := font.MeasureString(face, string(o.text[:i])).Ceil()
		if w >= x {
			if w-x < x-prev {
				return i
			}
			return i - 1
		}
		prev = w
	}
	return len(o.text)
}

// drawSearchOverlay paints a compact find bar at the top right of the window.
func (st *clientState) drawSearchOverlay(gtx layout.Context) {
	o := st.search
	if o == nil {
		return
	}
	o.clearHitRects()
	size := gtx.Constraints.Max
	if size.X < 1 || size.Y < 1 {
		return
	}
	style := st.tabStyle()
	px := max(11, int(float64(size.Y)*0.02))
	face := st.ensurePreviewFace(px)
	if face == nil {
		return
	}
	o.facePx = px
	rowH := max(22, px+8)
	const pad, gap, margin = 12, 6, 12
	panelW := min(640, size.X-2*margin)
	panelH := pad*2 + rowH*2 + gap
	if panelW < 200 || panelH <= 0 {
		return
	}
	img := image.NewRGBA(image.Rect(0, 0, panelW, panelH))
	draw.Draw(img, img.Bounds(), image.NewUniform(blend(style.bg, style.fg, 0.10)), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(0, 0, panelW, 1), image.NewUniform(style.accent), image.Point{}, draw.Src)

	ascent := face.Metrics().Ascent.Ceil()
	descent := face.Metrics().Descent.Ceil()
	drawText := func(text string, x, baseline int, c color.NRGBA) {
		d := font.Drawer{Dst: img, Src: image.NewUniform(c), Face: face, Dot: fixed.P(x, baseline)}
		d.DrawString(text)
	}

	y0 := pad
	o.closeBox = image.Rect(panelW-pad-rowH, y0, panelW-pad, y0+rowH)
	counterW := font.MeasureString(face, "0000/0000").Ceil() + 10
	o.field = image.Rect(pad, y0, panelW-pad-rowH-counterW, y0+rowH)
	if o.field.Dx() < 60 {
		o.field.Max.X = o.field.Min.X + 60
	}

	fieldBG := blend(style.bg, style.fg, 0.06)
	draw.Draw(img, o.field, image.NewUniform(fieldBG), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(o.field.Min.X, o.field.Max.Y-1, o.field.Max.X, o.field.Max.Y),
		image.NewUniform(blend(style.fg, style.bg, 0.5)), image.Point{}, draw.Src)

	textX := o.field.Min.X + 8
	textW := o.field.Dx() - 16
	o.fieldStart = 0
	if len(o.text) == 0 {
		drawText("Find", textX, o.field.Min.Y+(rowH-ascent-descent)/2+ascent, blend(style.fg, style.bg, 0.45))
	} else {
		before := string(o.text[:o.cursor])
		for o.fieldStart < o.cursor && font.MeasureString(face, before).Ceil() > textW-2 {
			o.fieldStart++
			before = string(o.text[o.fieldStart:o.cursor])
		}
		text := truncateText(face, string(o.text[o.fieldStart:]), textW)
		baseline := o.field.Min.Y + (rowH-ascent-descent)/2 + ascent
		drawText(text, textX, baseline, style.fg)
		caretX := textX + font.MeasureString(face, before).Ceil()
		if caretX <= o.field.Max.X-4 {
			draw.Draw(img, image.Rect(caretX, o.field.Min.Y+5, caretX+1, o.field.Max.Y-5),
				image.NewUniform(style.accent), image.Point{}, draw.Src)
		}
	}

	// Counter and close button.
	counter := "0/0"
	if p := o.pane; p != nil {
		switch {
		case p.searchLoading || p.searchComputing:
			counter = "…"
		case len(p.searchMatches) > 0:
			counter = fmt.Sprintf("%d/%d", min(p.searchIndex+1, len(p.searchMatches)), len(p.searchMatches))
		}
	}
	cw := font.MeasureString(face, counter).Ceil()
	drawText(counter, o.closeBox.Min.X-cw-8,
		y0+(rowH-ascent-descent)/2+ascent, blend(style.fg, style.bg, 0.30))
	draw.Draw(img, o.closeBox, image.NewUniform(fieldBG), image.Point{}, draw.Src)
	drawText("×", o.closeBox.Min.X+(o.closeBox.Dx()-font.MeasureString(face, "×").Ceil())/2,
		y0+(rowH-ascent-descent)/2+ascent, blend(style.fg, style.bg, 0.15))

	// Controls row: previous, next, case, scope.
	y1 := y0 + rowH + gap
	drawButton := func(r image.Rectangle, label string, active bool) {
		bg := fieldBG
		fg := blend(style.fg, style.bg, 0.25)
		if active {
			bg = style.activeBG
			fg = style.fg
			draw.Draw(img, image.Rect(r.Min.X, r.Max.Y-1, r.Max.X, r.Max.Y),
				image.NewUniform(style.accent), image.Point{}, draw.Src)
		}
		draw.Draw(img, r, image.NewUniform(bg), image.Point{}, draw.Src)
		x := r.Min.X + (r.Dx()-font.MeasureString(face, label).Ceil())/2
		drawText(label, x, r.Min.Y+(rowH-ascent-descent)/2+ascent, fg)
	}

	x := pad
	o.prev = image.Rect(x, y1, x+30, y1+rowH)
	x += 34
	o.next = image.Rect(x, y1, x+30, y1+rowH)
	x += 38
	caseW := max(34, font.MeasureString(face, "Aa").Ceil()+16)
	o.caseBox = image.Rect(x, y1, x+caseW, y1+rowH)
	x += caseW + 6
	scopeLabel := "History"
	if o.screenOnly {
		scopeLabel = "Screen"
	}
	scopeW := max(60, font.MeasureString(face, "History").Ceil()+16)
	o.scopeBox = image.Rect(x, y1, x+scopeW, y1+rowH)

	drawButton(o.prev, "↑", false)
	drawButton(o.next, "↓", false)
	drawButton(o.caseBox, "Aa", o.caseSensitive)
	drawButton(o.scopeBox, scopeLabel, false)

	x = size.X - panelW - margin
	y := st.tabBarH + margin
	if y+panelH > size.Y {
		y = max(margin, size.Y-panelH-margin)
	}
	if x < margin {
		x = margin
	}
	o.panel = image.Rect(x, y, x+panelW, y+panelH)
	stack := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
	defer stack.Pop()
	paint.NewImageOp(img).Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}
