// Package clientui is the first Gio desktop client for the TERM-IPC/1 core.
//
// It owns a window, one attached controller connection and the presentation of
// the core's panes. It never owns a session, a PTY or terminal state: every
// grid change arrives as a core snapshot or damage frame, and every input or
// command is a protocol message. The old in-process UI is intentionally not a
// dependency; the few helpers that are identical (key routing, split layout,
// tab strip drawing) are copied here and kept small.
package clientui

import (
	"errors"
	"fmt"
	"image"
	"io"
	"log/slog"
	"strings"

	"gioui.org/app"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/platform"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/ui"
)

// Options is the client presentation configuration.
type Options struct {
	// CorePath is the Unix socket of the local core.
	CorePath string
	// UI holds the resolved font, theme and policy presentation settings. The
	// session-owned options (NewSession, NewWindow, Quit, Reload) are unused:
	// sessions live in the core and this client owns one window.
	UI ui.Options
}

// Run connects to the core, attaches to the newest session (or creates one),
// opens the window and blocks until the window closes. Closing the window
// detaches this client; the core and its sessions keep running.
func Run(opts Options) error {
	if opts.CorePath == "" {
		return errors.New("clientui: CorePath is required")
	}
	uio := normalizeOptions(opts.UI)

	baseline := queryBaseline(uio)
	hello := protocol.Hello{
		AttachMode:    protocol.AttachController,
		Grid:          protocol.GridSize{Cols: 80, Rows: 24},
		CellPx:        protocol.CellSize{W: 8, H: 16},
		QueryBaseline: &baseline,
		ClientName:    "term-client",
	}
	conn, err := client.Dial(opts.CorePath, hello)
	if err != nil {
		return err
	}
	attached, pending, err := attachSession(conn, hello)
	if err != nil {
		_ = conn.Close()
		return err
	}

	st := newClientState(conn, uio)
	st.session = attached.SessionID
	st.applyTopology(attached.Tabs, attached.ActiveTab)
	// A fast worker can produce a snapshot before ATTACHED reaches us. Replay
	// anything read while waiting so no pane starts blank.
	for _, m := range pending {
		st.handleMessage(m)
	}

	w := new(app.Window)
	st.win = w
	defer st.close()

	w.Option(app.Title(uio.Title), app.Size(uio.Width, uio.Height))
	wake := func() {
		select {
		case <-st.done:
			return
		default:
		}
		w.Invalidate()
	}
	st.startReader(wake)
	chordTarget.Store(st)
	return st.eventLoop(w)
}

func normalizeOptions(o ui.Options) ui.Options {
	if o.Title == "" {
		o.Title = "term"
	}
	if o.FontSize <= 0 {
		o.FontSize = 14
	}
	if o.Width <= 0 {
		o.Width = 900
	}
	if o.Height <= 0 {
		o.Height = 600
	}
	if o.Opacity <= 0 {
		o.Opacity = 1
	}
	if o.Opacity > 1 {
		o.Opacity = 1
	}
	return o
}

// attachSession joins the most recently created session from HELLO_OK, or
// creates a new one when the core has none. Sessions are listed in creation
// order, so the last entry is the newest. Messages that race ahead of ATTACHED
// are returned so the caller can replay them once the topology exists.
func attachSession(conn *client.Conn, hello protocol.Hello) (*protocol.Attached, []protocol.Message, error) {
	ok := conn.HelloOK()
	sid := protocol.SessionID(0)
	for i := len(ok.Sessions) - 1; i >= 0; i-- {
		if ok.Sessions[i].Controllers == 0 {
			sid = ok.Sessions[i].ID
			break
		}
	}
	if sid == 0 {
		return createAttached(conn, hello)
	}
	if err := conn.Send(&protocol.Attach{
		SessionID:     sid,
		Mode:          protocol.AttachController,
		Grid:          hello.Grid,
		CellPx:        hello.CellPx,
		QueryBaseline: hello.QueryBaseline,
	}); err != nil {
		return nil, nil, fmt.Errorf("clientui: attach: %w", err)
	}
	attached, pending, err := waitAttached(conn)
	if err == nil {
		return attached, pending, nil
	}
	var perr *protocol.Error
	if errors.As(err, &perr) && perr.Code == protocol.CodeNotController {
		// Another window won the controller slot; open a new session rather
		// than refusing to start.
		return createAttached(conn, hello)
	}
	return nil, nil, err
}

func createAttached(conn *client.Conn, hello protocol.Hello) (*protocol.Attached, []protocol.Message, error) {
	if err := conn.Send(&protocol.CreateSession{Name: "term", Grid: hello.Grid, CellPx: hello.CellPx}); err != nil {
		return nil, nil, fmt.Errorf("clientui: create session: %w", err)
	}
	return waitAttached(conn)
}

func waitAttached(conn *client.Conn) (*protocol.Attached, []protocol.Message, error) {
	var pending []protocol.Message
	for i := 0; i < 16; i++ {
		m, err := conn.Read()
		if err != nil {
			return nil, nil, fmt.Errorf("clientui: waiting for attach: %w", err)
		}
		switch m := m.(type) {
		case *protocol.Attached:
			return m, pending, nil
		case *protocol.Error:
			return nil, nil, m
		default:
			pending = append(pending, m)
		}
	}
	return nil, nil, errors.New("clientui: core did not answer attach")
}

func (st *clientState) eventLoop(w *app.Window) error {
	var ops op.Ops
	tag := new(int)
	st.tag = tag
	filters := inputFilters(tag)

	var (
		lastTitle      string
		titleApplied   bool
		opacityDone    = st.opts.Opacity >= 1
		closingWindow  bool
		chordInstalled bool
	)

	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			if e.Err != nil {
				return e.Err
			}
			return nil

		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)

			// A focused tag is required for key.EditEvent and for the platform
			// to consider command keys handled.
			event.Op(gtx.Ops, tag)
			key.InputHintOp{Tag: tag, Hint: key.HintAny}.Add(gtx.Ops)
			if !gtx.Focused(tag) {
				gtx.Execute(key.FocusCmd{Tag: tag})
			}

			if !chordInstalled {
				chordInstalled = true
				go w.Run(func() { platform.InstallKeyChordHandler(dispatchKeyChord) })
			}

			if !opacityDone {
				opacityDone = true
				alpha := float64(st.opts.Opacity)
				// SetWindowOpacity is an AppKit property and must run on the
				// main thread; schedule it like the in-process UI does.
				go w.Run(func() {
					if err := platform.SetWindowOpacity(alpha); err != nil {
						slog.Debug("clientui: window opacity", "err", err)
					}
				})
			}

			if closeNow := st.processMessages(); closeNow && !closingWindow {
				closingWindow = true
				// Perform blocks until the event loop runs the task, so it must
				// not be called from this goroutine.
				go w.Perform(system.ActionClose)
			}
			if err := st.layout(gtx); err != nil {
				return err
			}
			st.pollClipboardAsk()
			st.pollSearchPrompt()
			st.pollPasteAsk()
			if st.clipboardWrite != "" {
				gtx.Execute(clipboard.WriteCmd{
					Type: "application/text",
					Data: io.NopCloser(strings.NewReader(st.clipboardWrite)),
				})
				st.clipboardWrite = ""
			}
			st.processEvents(gtx, filters)
			st.pollKeyChords(gtx)
			st.coalesceHidden()
			st.draw(gtx)

			title := st.windowTitle()
			if !titleApplied || title != lastTitle {
				titleApplied = true
				lastTitle = title
				go w.Option(app.Title(title))
			}

			e.Frame(gtx.Ops)
		}
	}
}

// layout assigns rectangles to every tab's panes, sizes every renderer and
// sends SetPaneSize for panes whose grid or cell metrics changed. Inactive
// tabs are laid out and sized too, so a hidden shell keeps the terminal width.
func (st *clientState) layout(gtx layout.Context) error {
	size := gtx.Constraints.Max

	st.tabBarH = 0
	if len(st.tabs) > 1 {
		st.tabBarH = gtx.Dp(unit.Dp(defaultTabBarHeight))
	}
	st.paneGap = max(1, gtx.Dp(unit.Dp(1)))

	st.bgRect = image.Rect(0, st.tabBarH, size.X, size.Y)
	content := st.bgRect
	if pad := gtx.Dp(st.opts.Padding); pad > 0 {
		content = content.Inset(pad)
	}
	if content.Dx() < 1 {
		content.Max.X = content.Min.X + 1
	}
	if content.Dy() < 1 {
		content.Max.Y = content.Min.Y + 1
	}
	for _, tab := range st.tabs {
		tab.layout(content, st.paneGap)
	}

	for _, p := range st.allPanes() {
		px := paneFontPx(gtx, st.opts, p)
		if err := st.ensureRenderer(p, px); err != nil {
			return err
		}
		pw := max(1, p.rect.Dx())
		ph := max(1, p.rect.Dy())
		p.rnd.Resize(pw, ph)
		cw, ch := p.rnd.CellSize()
		p.cellW, p.cellH = cw, ch
		cols := min(protocol.MaxGridCols, max(1, pw/max(cw, 1)))
		rows := min(protocol.MaxGridRows, max(1, ph/max(ch, 1)))
		if cols != p.cols || rows != p.rows {
			p.cols, p.rows = cols, rows
			p.viewportDirty = true
		}
		if cols != p.sentCols || rows != p.sentRows || cw != p.sentCellW || ch != p.sentCellH {
			p.sentCols, p.sentRows = cols, rows
			p.sentCellW, p.sentCellH = cw, ch
			st.send(&protocol.SetPaneSize{
				PaneID: p.id,
				Cols:   uint16(cols),
				Rows:   uint16(rows),
				CellPx: protocol.CellSize{W: uint16(cw), H: uint16(ch)},
			})
		}
	}
	return nil
}

// coalesceHidden folds the damage of panes in inactive tabs into a full
// repaint, so a background pane cannot accumulate an unbounded row list.
func (st *clientState) coalesceHidden() {
	visible := make(map[*paneState]struct{})
	if tab := st.activeTabState(); tab != nil {
		for _, p := range tab.panes() {
			visible[p] = struct{}{}
		}
	}
	for _, p := range st.allPanes() {
		if _, ok := visible[p]; !ok {
			p.coalesceDamage()
		}
	}
}

// windowTitle follows the focused pane's OSC 0/2 title, falling back to the
// configured window title.
func (st *clientState) windowTitle() string {
	if p := st.activePane(); p != nil {
		if title := p.mirror.Title(); title != "" {
			return title
		}
	}
	if st.opts.Title != "" {
		return st.opts.Title
	}
	return "term"
}
