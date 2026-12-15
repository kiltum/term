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
	"github.com/kiltum/term/internal/platform"
	"github.com/kiltum/term/internal/policy"
	"github.com/kiltum/term/internal/presentation"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/vt"
)

// pickerState is the session chooser shown when a launch has several sessions
// to choose from. It has no session attached until the user picks one.
type pickerState struct {
	sessions []protocol.SessionSummary
	// meta holds per-session titles, directories and previews from the
	// session-metadata feature. An older core leaves it nil.
	meta map[protocol.SessionID]protocol.SessionMeta
	// programs holds the program-status aggregate from the program-status
	// feature; nil when the core does not support it.
	programs map[protocol.SessionID]protocol.SessionProgram
	index    int
	rowStart int

	loading bool
	err     string
	rows    []image.Rectangle

	renameCh   chan pickerRenameResult
	renameBusy bool

	deleteCh   chan pickerDeleteResult
	deleteAsk  bool
	deleteBusy bool
}

// pickerDeleteResult is the outcome of a picker-initiated force delete.
type pickerDeleteResult struct {
	sid protocol.SessionID
	err error
}

// pickerRenameResult is the outcome of a picker-initiated rename.
type pickerRenameResult struct {
	sid  protocol.SessionID
	name string
	err  error
}

// attachResult is the outcome of a picker-initiated attach.
type attachResult struct {
	conn     *client.Conn
	attached *protocol.Attached
	pending  []protocol.Message
	err      error
}

// openPicker opens a window with no session and the session list.
func (m *windowManager) openPicker(sessions []protocol.SessionSummary, meta map[protocol.SessionID]protocol.SessionMeta, programs map[protocol.SessionID]protocol.SessionProgram) {
	m.mu.Lock()
	ui, currentVersion := m.ui, m.uiVersion
	m.mu.Unlock()
	st := newClientState(nil, ui)
	st.connect = m.connect
	st.localConnect = m.localConnect
	st.connectTarget = m.connectTarget
	st.localCorePath = m.corePath
	st.remoteCore = m.remote
	st.remoteTarget = m.remoteTarget
	if !m.remote {
		st.setIdentityCore(m.corePath)
	}
	st.picker = &pickerState{
		sessions: sessions,
		meta:     meta,
		programs: programs,
		index:    firstPickIndex(sessions),
		renameCh: make(chan pickerRenameResult, 1),
		deleteCh: make(chan pickerDeleteResult, 1),
	}
	st.quitAll = m.closeAll
	st.reloadConfig = m.requestReload
	registerChordClient(st)
	m.startWindow(st, ui, currentVersion)
}

func firstPickIndex(sessions []protocol.SessionSummary) int {
	for i, s := range sessions {
		if s.Controllers == 0 {
			return i
		}
	}
	return len(sessions)
}

// selectedMeta returns the metadata for the highlighted session.
func (p *pickerState) selectedMeta() (protocol.SessionMeta, bool) {
	if p.index < 0 || p.index >= len(p.sessions) {
		return protocol.SessionMeta{}, false
	}
	meta, ok := p.meta[p.sessions[p.index].ID]
	return meta, ok
}

// selectedProgram returns the highlighted session's aggregate, if any.
func (p *pickerState) selectedProgram() (protocol.SessionProgram, bool) {
	if p.index < 0 || p.index >= len(p.sessions) {
		return protocol.SessionProgram{}, false
	}
	prog, ok := p.programs[p.sessions[p.index].ID]
	return prog, ok
}

// beginAttach dials the chosen session (or creates one) off the event loop.
func (st *clientState) beginAttach(sid protocol.SessionID, create bool) {
	if st.picker == nil || st.picker.loading {
		return
	}
	st.picker.loading = true
	st.picker.err = ""
	st.invalidate()
	opts := st.opts
	go func() {
		conn, attached, pending, err := dialAttach(st.connect, opts, sid, create, false, "")
		result := attachResult{conn: conn, attached: attached, pending: pending, err: err}
		select {
		case <-st.done:
			if conn != nil {
				_ = conn.Close()
			}
			return
		default:
		}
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
		st.sharedSession = res.conn.Supports(protocol.FeatureSharedSession) > 0
		st.attachMode = protocol.AttachController
		if st.sharedSession {
			st.attachMode = protocol.AttachInteractive
		}
		st.sessionMetadata = res.conn.Supports(protocol.FeatureSessionMetadata) > 0
		st.deleteSupported = res.conn.Supports(protocol.FeatureSessionDelete) > 0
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

// pollPicker applies a completed rename or force delete on the event loop.
func (st *clientState) pollPicker() {
	if st.picker == nil {
		return
	}
	select {
	case res := <-st.picker.deleteCh:
		st.picker.deleteBusy = false
		if res.err != nil {
			st.picker.err = res.err.Error()
			st.invalidate()
			return
		}
		st.removePickerSession(res.sid)
		st.invalidate()
		return
	default:
	}
	select {
	case res := <-st.picker.renameCh:
		st.picker.renameBusy = false
		if res.err != nil {
			st.picker.err = res.err.Error()
			st.invalidate()
			return
		}
		if res.name == "" {
			// The prompt was cancelled or returned an empty name.
			return
		}
		for i := range st.picker.sessions {
			if st.picker.sessions[i].ID != res.sid {
				continue
			}
			st.picker.sessions[i].Name = res.name
			meta := st.picker.meta[res.sid]
			meta.Summary.Name = res.name
			if st.picker.meta != nil {
				st.picker.meta[res.sid] = meta
			}
		}
		st.invalidate()
	default:
	}
}

// removePickerSession drops a deleted session from the local chooser state.
func (st *clientState) removePickerSession(sid protocol.SessionID) {
	p := st.picker
	for i := range p.sessions {
		if p.sessions[i].ID == sid {
			p.sessions = append(p.sessions[:i], p.sessions[i+1:]...)
			break
		}
	}
	delete(p.meta, sid)
	delete(p.programs, sid)
	if p.index >= len(p.sessions) {
		p.index = len(p.sessions)
	}
	p.err = ""
}

// requestPickerDelete force-deletes the selected session after confirmation.
// The request and the connection run off the event loop.
func (st *clientState) requestPickerDelete() {
	p := st.picker
	if p == nil || p.loading || p.renameBusy || p.deleteBusy || st.connect == nil || p.deleteCh == nil {
		return
	}
	if p.index >= len(p.sessions) {
		return
	}
	sum := p.sessions[p.index]
	p.deleteAsk = false
	p.deleteBusy = true
	p.err = ""
	st.invalidate()
	opts := st.opts
	go func() {
		err := deleteSessionOver(st.connect, opts, sum.ID)
		select {
		case p.deleteCh <- pickerDeleteResult{sid: sum.ID, err: err}:
		case <-st.done:
		}
		st.frameInvalidate()
	}()
}

// deleteSessionOver removes a session on a short-lived connection with the
// manager's transport, so it works locally and over SSH.
func deleteSessionOver(connect connectFunc, uio presentation.Options, sid protocol.SessionID) error {
	conn, err := connect(clientHello(uio))
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if err := conn.Send(&protocol.DeleteSession{SessionID: sid}); err != nil {
		return err
	}
	for i := 0; i < 8; i++ {
		msg, err := conn.Read()
		if err != nil {
			return err
		}
		switch m := msg.(type) {
		case *protocol.SessionClosed:
			if m.SessionID != sid {
				return fmt.Errorf("core closed session %d instead of %d", m.SessionID, sid)
			}
			return nil
		case *protocol.Error:
			return m
		}
	}
	return fmt.Errorf("core did not confirm the session deletion")
}

// requestPickerRename prompts for a new session name and applies it. The prompt
// and the connection run off the event loop; the result returns on renameCh.
func (st *clientState) requestPickerRename() {
	p := st.picker
	if p == nil || p.loading || p.renameBusy || st.connect == nil || p.renameCh == nil {
		return
	}
	if p.index >= len(p.sessions) {
		return
	}
	sum := p.sessions[p.index]
	meta := p.meta[sum.ID]
	current := sum.Name
	if current == "" {
		current = meta.Title
	}
	p.renameBusy = true
	p.err = ""
	st.invalidate()
	opts := st.opts
	go func() {
		label := fmt.Sprintf("Rename session #%d", sum.ID)
		if current != "" {
			label += " (" + current + ")"
		}
		name, ok, err := platform.PromptText(label, "New name:")
		if err != nil || !ok || strings.TrimSpace(name) == "" {
			select {
			case p.renameCh <- pickerRenameResult{sid: sum.ID}:
			case <-st.done:
			}
			st.frameInvalidate()
			return
		}
		err = renameSessionOver(st.connect, opts, sum.ID, name)
		select {
		case p.renameCh <- pickerRenameResult{sid: sum.ID, name: strings.TrimSpace(name), err: err}:
		case <-st.done:
		}
		st.frameInvalidate()
	}()
}

// renameSessionOver renames a session on a short-lived connection with the
// manager's transport, so it works locally and over SSH.
func renameSessionOver(connect connectFunc, uio presentation.Options, sid protocol.SessionID, name string) error {
	conn, err := connect(clientHello(uio))
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if conn.Supports(protocol.FeatureSessionMetadata) == 0 {
		return fmt.Errorf("this core does not support renaming sessions")
	}
	if err := conn.Send(&protocol.Attach{
		SessionID: sid, Mode: protocol.AttachController,
		Grid:   protocol.GridSize{Cols: 80, Rows: 24},
		CellPx: protocol.CellSize{W: 8, H: 16},
	}); err != nil {
		return err
	}
	attached := false
	for i := 0; i < 4096; i++ {
		msg, err := conn.Read()
		if err != nil {
			return err
		}
		switch m := msg.(type) {
		case *protocol.Attached:
			attached = true
		case *protocol.Error:
			return m
		}
		if attached {
			break
		}
	}
	if !attached {
		return fmt.Errorf("core did not answer attach")
	}
	if err := conn.Send(&protocol.RenameSession{SessionID: sid, Name: name}); err != nil {
		return err
	}
	for i := 0; i < 8; i++ {
		msg, err := conn.Read()
		if err != nil {
			return err
		}
		switch m := msg.(type) {
		case *protocol.SessionRenamed:
			if m.SessionID == sid {
				return nil
			}
		case *protocol.Error:
			return m
		}
	}
	return fmt.Errorf("core did not confirm the rename")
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
	p := st.picker
	plain := !e.Modifiers.Contain(key.ModCommand) && !e.Modifiers.Contain(key.ModCtrl) && !e.Modifiers.Contain(key.ModAlt)
	if p.deleteAsk {
		if e.Name == key.NameEscape {
			p.deleteAsk = false
			st.invalidate()
			return
		}
		if plain {
			switch strings.ToLower(string(e.Name)) {
			case "y":
				st.requestPickerDelete()
				return
			case "n":
				p.deleteAsk = false
				st.invalidate()
				return
			}
		}
		return
	}
	if e.Name == key.NameEscape {
		st.requestClose()
		return
	}
	if p.loading || p.renameBusy || p.deleteBusy {
		return
	}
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
			// Gio reports character keys in uppercase regardless of Shift, so
			// case cannot distinguish g from G; the Shift modifier can.
			if e.Modifiers.Contain(key.ModShift) {
				p.index = n - 1
			} else {
				p.index = 0
			}
		case "r":
			st.requestPickerRename()
			return
		case "d":
			if plain && p.index < len(p.sessions) {
				p.deleteAsk = true
				p.err = ""
				st.invalidate()
			}
			return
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
			st.picker.index = st.picker.rowStart + i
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
	previewFace := st.ensurePreviewFace(max(8, px*3/5))
	img := renderPicker(size.X, size.Y, st.picker, style, face, previewFace, st.pickerPalette())
	textH := px
	if face != nil {
		m := face.Metrics()
		textH = m.Ascent.Ceil() + m.Descent.Ceil()
	}
	st.picker.rows = pickerRows(size, st.picker, textH)
	st.picker.rowStart, _ = pickerWindow(size, st.picker, textH)
	paint.NewImageOp(img).Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

// pickerPalette resolves preview colors from the client theme.
func (st *clientState) pickerPalette() vt.Palette {
	pal := st.opts.Palette
	if pal == (vt.Palette{}) {
		return vt.DefaultPalette()
	}
	return pal
}

const (
	pickerPadding  = 24
	pickerTitleGap = 8
	// pickerPreviewCols and pickerPreviewRows request the preview sample size.
	pickerPreviewCols = 48
	pickerPreviewRows = 12
	// pickerPreviewGap separates the session list from the preview panel.
	pickerPreviewGap = 16
	// pickerMinPreviewWidth is the narrowest window that shows a preview.
	pickerMinPreviewWidth = 620
)

// pickerLayout returns the panel rectangle and row height.
func pickerLayout(size image.Point, picker *pickerState, fontPx int) (image.Rectangle, int) {
	rowH := max(24, fontPx+10)
	widthFactor, maxWidth := 2.0/3.0, 880
	if pickerHasPreview(picker) && size.X >= pickerMinPreviewWidth {
		// A preview needs more room than the plain chooser.
		widthFactor, maxWidth = 4.0/5.0, 1080
	}
	width := min(max(360, int(float64(size.X)*widthFactor)), maxWidth)
	width = min(width, size.X-2*pickerPadding)
	rows := len(picker.sessions) + 1
	height := pickerPadding*2 + rowH + pickerTitleGap // title and gap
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

// pickerHasPreview reports whether any listed session arrived with a sample.
func pickerHasPreview(picker *pickerState) bool {
	if picker == nil {
		return false
	}
	for _, meta := range picker.meta {
		if meta.Preview != nil {
			return true
		}
	}
	return false
}

// pickerShowsPreview reports whether the chooser has room and data for the
// preview panel.
func pickerShowsPreview(picker *pickerState, size image.Point) bool {
	return size.X >= pickerMinPreviewWidth && pickerHasPreview(picker)
}

// pickerColumns splits the panel into the session list and the preview.
func pickerColumns(panel image.Rectangle, showPreview bool) (list, preview image.Rectangle) {
	if !showPreview {
		return panel, image.Rectangle{}
	}
	previewW := min(420, panel.Dx()*9/20)
	split := panel.Max.X - previewW - pickerPadding/2
	return image.Rect(panel.Min.X, panel.Min.Y, split-pickerPreviewGap/2, panel.Max.Y),
		image.Rect(split+pickerPreviewGap/2, panel.Min.Y, panel.Max.X, panel.Max.Y)
}

func pickerRows(size image.Point, picker *pickerState, fontPx int) []image.Rectangle {
	panel, rowH := pickerLayout(size, picker, fontPx)
	list, _ := pickerColumns(panel, pickerShowsPreview(picker, size))
	start, end := pickerWindow(size, picker, fontPx)
	rows := make([]image.Rectangle, 0, end-start)
	y := panel.Min.Y + pickerPadding + rowH + pickerTitleGap + start*rowH
	for i := start; i < end; i++ {
		rows = append(rows, image.Rect(list.Min.X+pickerPadding/2, y, list.Max.X-pickerPadding/2, y+rowH))
		y += rowH
	}
	return rows
}

// pickerWindow returns the visible item range, keeping the selected row in
// view when the panel cannot show every session.
func pickerWindow(size image.Point, picker *pickerState, fontPx int) (start, end int) {
	total := len(picker.sessions) + 1
	panel, rowH := pickerLayout(size, picker, fontPx)
	avail := panel.Dy() - 2*pickerPadding - 2*rowH - pickerTitleGap
	if picker.err != "" {
		avail -= rowH
	}
	maxRows := max(1, avail/rowH)
	if maxRows > total {
		maxRows = total
	}
	start = clampInt(picker.index-maxRows+1, 0, max(0, total-maxRows))
	return start, start + maxRows
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func renderPicker(width, height int, picker *pickerState, style tabStyle, face, previewFace font.Face, pal vt.Palette) *image.RGBA {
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

	list, preview := pickerColumns(panel, pickerShowsPreview(picker, image.Pt(width, height)))

	title := "Select a session"
	drawText(title, panel.Min.X+pickerPadding, panel.Min.Y+pickerPadding+ascent, style.fg)
	rows := pickerRows(image.Pt(width, height), picker, textH)
	rowStart, _ := pickerWindow(image.Pt(width, height), picker, textH)
	if !preview.Empty() && len(rows) > 0 {
		// Keep the preview inside the row block so the footer stays clear.
		preview.Max.Y = rows[len(rows)-1].Max.Y
	}
	for rowIdx, r := range rows {
		i := rowStart + rowIdx
		selected := i == picker.index
		if selected {
			draw.Draw(img, r, image.NewUniform(style.activeBG), image.Point{}, draw.Src)
			draw.Draw(img, image.Rect(r.Min.X, r.Min.Y, r.Min.X+3, r.Max.Y),
				image.NewUniform(style.accent), image.Point{}, draw.Src)
		}
		var text string
		status := "free"
		c := style.fg
		dim := blend(style.fg, style.bg, 0.45)
		if i >= len(picker.sessions) {
			text = "+ New session"
			if picker.loading && selected {
				text = "starting a new session…"
			}
		} else {
			sum := picker.sessions[i]
			if sum.Controllers > 0 {
				status = "attached"
				c = dim
			}
			primary, detail := pickerLabels(sum, picker.meta[sum.ID])
			if state := pickerProgramState(picker.programs[sum.ID]); state != "" {
				if detail != "" {
					detail += "  ·  " + state
				} else {
					detail = state
				}
			}
			text = fmt.Sprintf("#%d  %s", sum.ID, primary)
			if detail != "" {
				text += "  —  " + detail
			}
		}
		if selected && picker.loading {
			text = "attaching…"
		}
		if selected && picker.renameBusy {
			text = "renaming…"
		}
		if selected && picker.deleteBusy {
			text = "deleting…"
		}
		statusX := list.Max.X - pickerPadding/2
		if i < len(picker.sessions) {
			statusW := font.MeasureString(face, status).Ceil()
			drawText(status, statusX-statusW-8, textY(r.Min.Y), dim)
			statusX -= statusW + 16
		}
		text = truncateText(face, text, max(0, statusX-(r.Min.X+12)))
		drawText(text, r.Min.X+12, textY(r.Min.Y), c)
	}

	if !preview.Empty() {
		if meta, ok := picker.selectedMeta(); ok {
			prog, _ := picker.selectedProgram()
			drawPickerPreview(img, preview, meta, prog, style, previewFace, pal)
		}
	}

	footer := "↑/↓ choose   Enter attach   r rename   d delete   Esc cancel"
	footerColor := blend(style.fg, style.bg, 0.25)
	if picker.deleteAsk && picker.index < len(picker.sessions) {
		footer = fmt.Sprintf("Delete session #%d?   y delete   n cancel", picker.sessions[picker.index].ID)
		footerColor = color.NRGBA{R: 0xff, G: 0x8a, B: 0x80, A: 0xff}
	}
	if picker.deleteBusy {
		footer = "deleting session…"
	}
	footerY := panel.Max.Y - pickerPadding - descent
	if picker.err != "" {
		drawText(truncateText(face, picker.err, panel.Dx()-2*pickerPadding), panel.Min.X+pickerPadding,
			footerY-ascent-descent, color.NRGBA{R: 0xff, G: 0x8a, B: 0x80, A: 0xff})
	}
	drawText(footer, panel.Min.X+pickerPadding, footerY, footerColor)
	return img
}

// pickerLabels builds a row's primary and secondary labels. A user-chosen name
// wins; otherwise the terminal title identifies the session, with the working
// directory as detail.
func pickerLabels(sum protocol.SessionSummary, meta protocol.SessionMeta) (primary, detail string) {
	name := policy.SanitizeText(sum.Name, 128)
	title := policy.SanitizeText(meta.Title, 200)
	cwd := policy.SanitizeText(meta.CWD, 300)
	named := name != "" && name != "term"
	switch {
	case named:
		primary = name
		detail = title
	case title != "":
		primary = title
	default:
		primary = fmt.Sprintf("session %d", sum.ID)
	}
	if cwd != "" && cwd != primary && cwd != detail {
		if detail != "" {
			detail += "  ·  " + cwd
		} else {
			detail = cwd
		}
	}
	return primary, detail
}

// truncateText shortens text with an ellipsis so it fits maxW pixels.
func truncateText(face font.Face, text string, maxW int) string {
	if maxW <= 0 || face == nil {
		return ""
	}
	if font.MeasureString(face, text).Ceil() <= maxW {
		return text
	}
	ellipsis := "…"
	ew := font.MeasureString(face, ellipsis).Ceil()
	if ew > maxW {
		return ""
	}
	runes := []rune(text)
	lo, hi := 0, len(runes)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if font.MeasureString(face, string(runes[:mid])).Ceil()+ew <= maxW {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return string(runes[:lo]) + ellipsis
}

// drawPickerPreview paints the selected session's metadata and sampled grid.
func drawPickerPreview(img *image.RGBA, rect image.Rectangle, meta protocol.SessionMeta, prog protocol.SessionProgram, style tabStyle, face font.Face, pal vt.Palette) {
	if rect.Empty() {
		return
	}
	bg := blend(style.bg, style.fg, 0.04)
	draw.Draw(img, rect, image.NewUniform(bg), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(rect.Min.X, rect.Min.Y, rect.Min.X+1, rect.Max.Y),
		image.NewUniform(blend(style.fg, style.bg, 0.7)), image.Point{}, draw.Src)
	if face == nil {
		return
	}
	ascent := face.Metrics().Ascent.Ceil()
	descent := face.Metrics().Descent.Ceil()
	textH := ascent + descent
	inner := rect.Inset(pickerPadding / 2)

	title := meta.Title
	if title == "" {
		title = meta.Summary.Name
	}
	if title == "" {
		title = fmt.Sprintf("session %d", meta.Summary.ID)
	}
	x := inner.Min.X
	y := inner.Min.Y
	drawLine := func(text string, c color.NRGBA) {
		d := font.Drawer{Dst: img, Src: image.NewUniform(c), Face: face, Dot: fixed.P(x, y+ascent)}
		d.DrawString(truncateText(face, text, inner.Dx()))
		y += textH
	}
	drawLine(title, style.fg)
	if state := pickerProgramDetail(prog); state != "" {
		drawLine(state, blend(style.fg, style.bg, 0.15))
	}
	if meta.CWD != "" {
		drawLine(meta.CWD, blend(style.fg, style.bg, 0.4))
	}
	y += 4
	if meta.Preview == nil {
		drawLine("no preview yet", blend(style.fg, style.bg, 0.35))
		return
	}
	drawGridSample(img, image.Rect(inner.Min.X, y, inner.Max.X, inner.Max.Y), meta.Preview, style, face, pal)
}

// drawGridSample renders a sampled terminal grid with the client's font and
// theme. It is deliberately per-cell: the sample is at most 160x64 cells.
func drawGridSample(img *image.RGBA, rect image.Rectangle, pv *protocol.SessionPreview, style tabStyle, face font.Face, pal vt.Palette) {
	if rect.Empty() || pv == nil || len(pv.Lines) == 0 || pv.Cols == 0 {
		return
	}
	cellW := font.MeasureString(face, "M").Ceil()
	if cellW < 1 {
		cellW = 1
	}
	m := face.Metrics()
	cellH := m.Ascent.Ceil() + m.Descent.Ceil()
	if cellH < 1 {
		cellH = 1
	}
	ascent := m.Ascent.Ceil()
	defFG := style.fg
	baseBG := blend(style.bg, style.fg, 0.04)

	maxRows := rect.Dy() / cellH
	maxCols := rect.Dx() / cellW
	lines := pv.Lines
	if len(lines) > maxRows {
		lines = lines[len(lines)-maxRows:]
	}
	for row, line := range lines {
		y := rect.Min.Y + row*cellH
		col := 0
		for _, c := range line.Cells {
			if col >= maxCols {
				break
			}
			if c.Width == 0 {
				continue
			}
			x := rect.Min.X + col*cellW
			width := cellW
			if c.Width > 1 {
				width = cellW * 2
			}
			if c.Attr&vt.AttrReverse != 0 {
				c.FG, c.BG = c.BG, c.FG
			}
			bg := baseBG
			if c.BG.Mode != vt.ColorDefault {
				bg = resolvePreviewColor(c.BG, baseBG, pal)
			}
			cellRect := image.Rect(x, y, min(x+width, rect.Max.X), y+cellH)
			if !cellRect.Empty() {
				draw.Draw(img, cellRect, image.NewUniform(bg), image.Point{}, draw.Src)
			}
			text := previewCellText(c, pv.Clusters)
			if text != "" {
				fg := defFG
				if c.FG.Mode != vt.ColorDefault {
					fg = resolvePreviewColor(c.FG, defFG, pal)
				}
				d := font.Drawer{
					Dst: img, Src: image.NewUniform(fg), Face: face,
					Dot: fixed.P(x, y+ascent),
				}
				d.DrawString(text)
			}
			col += int(c.Width)
		}
	}
}

// pickerProgramState returns a compact state label for a picker row.
func pickerProgramState(prog protocol.SessionProgram) string {
	if !prog.HasState {
		return ""
	}
	state := prog.State.String()
	if kind := policy.SanitizeText(prog.Kind, 16); prog.State == vt.ProgramBlocked && kind != "" {
		state += " · " + kind
	}
	return state
}

// pickerProgramDetail returns the state plus the nearest message for the
// preview panel.
func pickerProgramDetail(prog protocol.SessionProgram) string {
	state := pickerProgramState(prog)
	if state == "" {
		return ""
	}
	if msg := policy.SanitizeText(prog.Msg, 200); msg != "" {
		return state + "  —  " + msg
	}
	return state
}

// previewCellText resolves a cell's text, including grapheme clusters.
func previewCellText(c vt.Cell, clusters map[uint32]string) string {
	if c.Cluster != 0 {
		if text, ok := clusters[c.Cluster]; ok && text != "" {
			return text
		}
	}
	if c.Rune == 0 || c.Rune == ' ' {
		return ""
	}
	return string(c.Rune)
}

// resolvePreviewColor maps a terminal color to RGB using the client palette.
func resolvePreviewColor(c vt.Color, def color.NRGBA, pal vt.Palette) color.NRGBA {
	switch c.Mode {
	case vt.ColorDefault:
		return def
	case vt.ColorIndexed:
		pc := pal[c.Index()]
		if pc.Mode != vt.ColorRGB {
			pc = vt.DefaultPalette()[c.Index()]
		}
		return color.NRGBA{R: pc.R, G: pc.G, B: pc.B, A: 255}
	case vt.ColorRGB:
		return color.NRGBA{R: c.R, G: c.G, B: c.B, A: 255}
	default:
		return def
	}
}
