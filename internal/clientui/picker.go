package clientui

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"strings"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/paint"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/protocol"
)

// pickerState is the session chooser shown when a launch has several sessions
// to choose from. It has no session attached until the user picks one.
type pickerState struct {
	sessions []protocol.SessionSummary
	index    int
	loading  bool
	err      string
	rows     []image.Rectangle
}

// attachResult is the outcome of a picker-initiated attach.
type attachResult struct {
	conn     *client.Conn
	attached *protocol.Attached
	pending  []protocol.Message
	err      error
}

// listCoreSessions performs a HELLO-only listing. It never attaches.
func listCoreSessions(corePath string) ([]protocol.SessionSummary, error) {
	conn, err := client.Dial(corePath, protocol.Hello{
		AttachMode: protocol.AttachObserver,
		Grid:       protocol.GridSize{Cols: 80, Rows: 24},
		CellPx:     protocol.CellSize{W: 8, H: 16},
		ClientName: "term-picker",
	})
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	sessions := conn.HelloOK().Sessions
	if sessions == nil {
		sessions = []protocol.SessionSummary{}
	}
	return sessions, nil
}

// openPicker opens a window with no session and the session list.
func (m *windowManager) openPicker(sessions []protocol.SessionSummary) {
	m.mu.Lock()
	ui := m.ui
	m.mu.Unlock()
	st := newClientState(nil, ui)
	st.corePath = m.corePath
	st.picker = &pickerState{sessions: sessions, index: firstPickIndex(sessions)}
	st.quitAll = m.closeAll
	st.reloadConfig = m.requestReload
	registerChordClient(st)
	m.startWindow(st, ui)
}

func firstPickIndex(sessions []protocol.SessionSummary) int {
	for i, s := range sessions {
		if s.Controllers == 0 {
			return i
		}
	}
	return len(sessions)
}

// beginAttach dials the chosen session (or creates one) off the event loop.
func (st *clientState) beginAttach(sid protocol.SessionID, create bool) {
	if st.picker == nil || st.picker.loading {
		return
	}
	st.picker.loading = true
	st.picker.err = ""
	st.invalidate()
	go func() {
		conn, attached, pending, err := dialAttach(st.corePath, st.opts, sid, create)
		result := attachResult{conn: conn, attached: attached, pending: pending, err: err}
		select {
		case st.attachCh <- result:
		case <-st.done:
			if conn != nil {
				_ = conn.Close()
			}
		}
	}()
}

// pollAttach applies an attach result on the event loop.
func (st *clientState) pollAttach() {
	select {
	case res := <-st.attachCh:
		if res.err != nil {
			if res.conn != nil {
				_ = res.conn.Close()
			}
			if st.picker != nil {
				st.picker.loading = false
				st.picker.err = res.err.Error()
			}
			st.invalidate()
			return
		}
		st.conn = res.conn
		st.session = res.attached.SessionID
		st.applyTopology(res.attached.Tabs, res.attached.ActiveTab)
		for _, msg := range res.pending {
			st.handleMessage(msg)
		}
		st.picker = nil
		st.startReader(st.invalidate)
		st.invalidate()
	default:
	}
}

// processPickerEvents handles input while the chooser is visible.
func (st *clientState) processPickerEvents(gtx layout.Context, filters []event.Filter) {
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		switch ev := ev.(type) {
		case key.FocusEvent:
			st.setFocused(ev.Focus)
		case key.EditEvent:
			// The picker does not accept text input.
		case key.Event:
			st.handlePickerKey(ev)
		case pointer.Event:
			st.handlePickerPointer(ev)
		}
	}
}

func (st *clientState) handlePickerKey(e key.Event) {
	if e.State != key.Press || st.picker == nil {
		return
	}
	if e.Name == key.NameEscape {
		st.requestWindowClose()
		return
	}
	if st.picker.loading {
		return
	}
	p := st.picker
	n := len(p.sessions) + 1
	switch e.Name {
	case key.NameUpArrow:
		p.index = (p.index - 1 + n) % n
	case key.NameDownArrow:
		p.index = (p.index + 1) % n
	case key.NameHome:
		p.index = 0
	case key.NameEnd:
		p.index = n - 1
	case key.NamePageUp:
		p.index = max(0, p.index-5)
	case key.NamePageDown:
		p.index = min(n-1, p.index+5)
	case key.NameReturn, key.NameEnter:
		st.activatePickerRow()
		return
	case key.NameLeftArrow, key.NameRightArrow, key.NameDeleteBackward,
		key.NameDeleteForward, key.NameTab, key.NameSpace, key.NameCtrl,
		key.NameShift, key.NameAlt, key.NameSuper, key.NameCommand,
		key.NameF1, key.NameF2, key.NameF3, key.NameF4, key.NameF5, key.NameF6,
		key.NameF7, key.NameF8, key.NameF9, key.NameF10, key.NameF11, key.NameF12,
		key.NameBack, key.NameEscape:
		return
	default:
		name := strings.ToLower(string(e.Name))
		switch name {
		case "k":
			p.index = (p.index - 1 + n) % n
		case "j":
			p.index = (p.index + 1) % n
		case "g":
			if string(e.Name) == "G" {
				p.index = n - 1
			} else {
				p.index = 0
			}
		default:
			return
		}
	}
	st.invalidate()
}

func (st *clientState) handlePickerPointer(ev pointer.Event) {
	if ev.Kind != pointer.Press || !ev.Buttons.Contain(pointer.ButtonPrimary) || st.picker == nil || st.picker.loading {
		return
	}
	pt := image.Pt(int(ev.Position.X), int(ev.Position.Y))
	for i, r := range st.picker.rows {
		if pt.In(r) {
			st.picker.index = i
			st.activatePickerRow()
			return
		}
	}
	st.invalidate()
}

// activatePickerRow attaches the selected session or creates a new one.
func (st *clientState) activatePickerRow() {
	if st.picker == nil || st.picker.loading {
		return
	}
	i := st.picker.index
	if i >= len(st.picker.sessions) {
		st.beginAttach(0, true)
		return
	}
	sum := st.picker.sessions[i]
	if sum.Controllers > 0 {
		st.picker.err = fmt.Sprintf("session %d is already attached to a window", sum.ID)
		st.invalidate()
		return
	}
	st.beginAttach(sum.ID, false)
}

// drawPicker paints the chooser. Rows are recorded for pointer hit testing.
func (st *clientState) drawPicker(gtx layout.Context) {
	size := gtx.Constraints.Max
	if size.X < 1 || size.Y < 1 {
		return
	}
	style := st.tabStyle()
	px := max(12, int(float64(size.Y)*0.025))
	face := st.ensureTabFace(px)
	img := renderPicker(size.X, size.Y, st.picker, style, face)
	textH := px
	if face != nil {
		m := face.Metrics()
		textH = m.Ascent.Ceil() + m.Descent.Ceil()
	}
	st.picker.rows = pickerRows(size, st.picker, textH)
	paint.NewImageOp(img).Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

const (
	pickerPadding  = 24
	pickerTitleGap = 8
)

// pickerLayout returns the panel rectangle and row height.
func pickerLayout(size image.Point, picker *pickerState, fontPx int) (image.Rectangle, int) {
	rowH := max(24, fontPx+10)
	width := min(max(360, size.X*2/3), 720)
	width = min(width, size.X-2*pickerPadding)
	rows := len(picker.sessions) + 1
	height := pickerPadding*2 + rowH // title
	height += rows * rowH
	height += rowH // footer
	if picker.err != "" {
		height += rowH
	}
	maxHeight := size.Y - 2*pickerPadding
	if height > maxHeight {
		height = maxHeight
	}
	x0 := (size.X - width) / 2
	y0 := (size.Y - height) / 2
	return image.Rect(x0, y0, x0+width, y0+height), rowH
}

func pickerRows(size image.Point, picker *pickerState, fontPx int) []image.Rectangle {
	panel, rowH := pickerLayout(size, picker, fontPx)
	rows := make([]image.Rectangle, 0, len(picker.sessions)+1)
	y := panel.Min.Y + pickerPadding + rowH + pickerTitleGap
	for i := 0; i <= len(picker.sessions); i++ {
		rows = append(rows, image.Rect(panel.Min.X+pickerPadding/2, y, panel.Max.X-pickerPadding/2, y+rowH))
		y += rowH
	}
	return rows
}

func renderPicker(width, height int, picker *pickerState, style tabStyle, face font.Face) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(img, img.Bounds(), image.NewUniform(style.bg), image.Point{}, draw.Src)
	if picker == nil || face == nil {
		return img
	}
	panel, rowH := pickerLayout(image.Pt(width, height), picker, face.Metrics().Ascent.Ceil()+face.Metrics().Descent.Ceil())
	draw.Draw(img, panel, image.NewUniform(blend(style.bg, style.fg, 0.10)), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(panel.Min.X, panel.Min.Y, panel.Max.X, panel.Min.Y+1),
		image.NewUniform(style.accent), image.Point{}, draw.Src)

	drawText := func(text string, x, baseline int, c color.NRGBA) {
		d := font.Drawer{Dst: img, Src: image.NewUniform(c), Face: face, Dot: fixed.P(x, baseline)}
		d.DrawString(text)
	}
	ascent := face.Metrics().Ascent.Ceil()
	descent := face.Metrics().Descent.Ceil()
	textH := ascent + descent
	textY := func(rowTop int) int { return rowTop + (rowH-textH)/2 + ascent }

	title := "Select a session"
	drawText(title, panel.Min.X+pickerPadding, panel.Min.Y+pickerPadding+ascent, style.fg)
	rows := pickerRows(image.Pt(width, height), picker, textH)
	for i, r := range rows {
		selected := i == picker.index
		if selected {
			draw.Draw(img, r, image.NewUniform(style.activeBG), image.Point{}, draw.Src)
			draw.Draw(img, image.Rect(r.Min.X, r.Min.Y, r.Min.X+3, r.Max.Y),
				image.NewUniform(style.accent), image.Point{}, draw.Src)
		}
		var text string
		c := style.fg
		if i >= len(picker.sessions) {
			text = "+ New session"
			if picker.loading && selected {
				text = "starting a new session…"
			}
		} else {
			s := picker.sessions[i]
			status := "free"
			if s.Controllers > 0 {
				status = "attached"
				c = blend(style.fg, style.bg, 0.45)
			}
			text = fmt.Sprintf("#%d  %-8s  %d tab(s)  %d pane(s)  %s", s.ID, status, s.Tabs, s.Panes, s.Name)
		}
		if selected && picker.loading && i == picker.index {
			text = "attaching…"
		}
		drawText(text, r.Min.X+12, textY(r.Min.Y), c)
	}
	footer := "↑/↓ choose   Enter attach   Esc cancel"
	footerY := panel.Max.Y - pickerPadding - descent
	if picker.err != "" {
		drawText(picker.err, panel.Min.X+pickerPadding, footerY-ascent-descent, color.NRGBA{R: 0xff, G: 0x8a, B: 0x80, A: 0xff})
	}
	drawText(footer, panel.Min.X+pickerPadding, footerY, blend(style.fg, style.bg, 0.25))
	return img
}
