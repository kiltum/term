// Package ui is the Gio application shell: window, input, and presentation.
package ui

import (
	"io"
	"log/slog"
	"time"
	"unicode"

	"gioui.org/app"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/kiltum/term/internal/input"
	"github.com/kiltum/term/internal/render"
	"github.com/kiltum/term/internal/session"
	"github.com/kiltum/term/vt"
)

const (
	blinkHalf    = 500 * time.Millisecond
	syncTimeout  = time.Second
	maxPasteSize = 1 << 20
)

// Options configures the main window.
type Options struct {
	Title    string
	FontSize unit.Sp
	Width    unit.Dp
	Height   unit.Dp
}

type appState struct {
	win  *app.Window
	sess *session.Session
	tag  *int

	scrollOffset   int
	lastScrollback int
	viewportDirty  bool
	wheelAccum     float32

	lastMouseButton input.MouseButton
	rows            int
	cellW, cellH    int
	focused         bool
}

// Run opens the terminal window and blocks until it is closed.
func Run(sess *session.Session, opts Options) error {
	if opts.Title == "" {
		opts.Title = "term"
	}
	if opts.FontSize <= 0 {
		opts.FontSize = 14
	}
	if opts.Width <= 0 {
		opts.Width = 900
	}
	if opts.Height <= 0 {
		opts.Height = 600
	}

	w := new(app.Window)
	w.Option(app.Title(opts.Title), app.Size(opts.Width, opts.Height))
	defer sess.Close()

	a := &appState{
		win:     w,
		sess:    sess,
		tag:     new(int),
		rows:    24,
		focused: true,
	}
	filters := inputFilters(a.tag)

	stop := make(chan struct{})
	defer close(stop)
	go a.watchDamage(stop)

	var (
		ops       op.Ops
		rnd       *render.Renderer
		fontPx    int
		lastCols  int
		lastRows  int
		lastTitle = opts.Title
		closing   bool
	)
	defer func() {
		if rnd != nil {
			_ = rnd.Close()
		}
	}()

	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			return e.Err

		case app.FrameEvent:
			slog.Debug("frame", "size", e.Size)
			gtx := app.NewContext(&ops, e)

			// A focused tag is required for key.EditEvent and for the platform
			// to consider command keys (Return, Tab, arrows) handled.
			event.Op(gtx.Ops, a.tag)
			key.InputHintOp{Tag: a.tag, Hint: key.HintAny}.Add(gtx.Ops)
			if !gtx.Focused(a.tag) {
				gtx.Execute(key.FocusCmd{Tag: a.tag})
			}

			px := gtx.Sp(opts.FontSize)
			if px < 6 {
				px = 6
			}
			if rnd == nil || px != fontPx {
				if rnd != nil {
					_ = rnd.Close()
				}
				var err error
				rnd, err = render.New(px)
				if err != nil {
					return err
				}
				fontPx = px
				lastCols, lastRows = 0, 0
				a.viewportDirty = true
			}
			a.cellW, a.cellH = rnd.CellSize()

			size := gtx.Constraints.Max
			cols := size.X / a.cellW
			rows := size.Y / a.cellH
			if cols < 1 {
				cols = 1
			}
			if rows < 1 {
				rows = 1
			}
			if cols != lastCols || rows != lastRows {
				if err := sess.Resize(cols, rows); err != nil {
					slog.Debug("resize", "err", err)
				}
				lastCols, lastRows = cols, rows
				a.viewportDirty = true
			}
			a.rows = rows
			rnd.Resize(size.X, size.Y)

			a.processEvents(gtx, filters)

			title := opts.Title
			blinkOn := true
			var events []vt.Event
			sess.WithScreen(func(sc *vt.Screen) {
				sb := sc.ScrollbackLen()
				if a.scrollOffset > 0 {
					// Keep the viewport anchored when new lines arrive.
					a.scrollOffset += sb - a.lastScrollback
					if a.scrollOffset < 0 {
						a.scrollOffset = 0
					}
					if a.scrollOffset > sb {
						a.scrollOffset = sb
					}
					a.viewportDirty = true
				}
				a.lastScrollback = sb
				if a.scrollOffset > sb {
					a.scrollOffset = sb
				}

				d := sc.TakeDamage()
				if a.viewportDirty {
					d.Full = true
					a.viewportDirty = false
				}
				if t := sc.Title(); t != "" {
					title = t
				}
				events = sc.DrainEvents()

				cur := sc.Cursor()
				if cur.Blink && cur.Visible && a.focused && a.scrollOffset == 0 && !sc.Modes().SynchronizedOutput {
					blinkOn = blinkPhase(gtx.Now)
					gtx.Execute(op.InvalidateCmd{At: nextBlink(gtx.Now)})
				}
				rnd.Draw(sc, d, render.View{ScrollOffset: a.scrollOffset, CursorOn: blinkOn})
			})
			a.handleEvents(events)

			if title != lastTitle {
				lastTitle = title
				// Option, like Perform, waits for the event loop.
				go w.Option(app.Title(title))
			}

			paint.NewImageOp(rnd.Image()).Add(gtx.Ops)
			paint.PaintOp{}.Add(gtx.Ops)
			e.Frame(gtx.Ops)

			if !closing {
				select {
				case <-sess.Done():
					closing = true
					slog.Debug("scheduling window close")
					// Perform blocks until the event loop runs the queued
					// task, so it must not be called from this goroutine.
					go w.Perform(system.ActionClose)
				default:
				}
			}
		}
	}
}

// watchDamage coalesces session output. Synchronized output (DECSET 2026) holds
// frames until the application resets it, with a safety timeout.
func (a *appState) watchDamage(stop <-chan struct{}) {
	var syncTimer *time.Timer
	for {
		select {
		case <-stop:
			if syncTimer != nil {
				syncTimer.Stop()
			}
			return
		case <-a.sess.Damage():
			if a.sess.Modes().SynchronizedOutput {
				if syncTimer == nil {
					syncTimer = time.AfterFunc(syncTimeout, a.win.Invalidate)
				}
				continue
			}
			if syncTimer != nil {
				syncTimer.Stop()
				syncTimer = nil
			}
			a.win.Invalidate()
		case <-a.sess.Done():
			a.win.Invalidate()
			return
		}
	}
}

func (a *appState) processEvents(gtx layout.Context, filters []event.Filter) {
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		switch ev := ev.(type) {
		case key.FocusEvent:
			a.focused = ev.Focus
			slog.Debug("focus", "focused", ev.Focus)
			if a.sess.Modes().FocusEvents {
				if ev.Focus {
					a.writeRaw([]byte("\x1b[I"))
				} else {
					a.writeRaw([]byte("\x1b[O"))
				}
			}
		case key.EditEvent:
			if ev.Text != "" {
				slog.Debug("text input", "bytes", len(ev.Text))
				a.write(input.EncodeText(ev.Text))
			}
		case key.Event:
			slog.Debug("key", "name", ev.Name, "mods", ev.Modifiers, "state", ev.State)
			a.handleKey(gtx, ev)
		case pointer.Event:
			a.handlePointer(gtx, ev)
		case transfer.DataEvent:
			a.handleTransfer(ev)
		}
	}
}

func (a *appState) handleKey(gtx layout.Context, e key.Event) {
	if e.State != key.Press {
		return
	}

	if e.Modifiers.Contain(key.ModCommand) {
		if e.Name == "Q" || e.Name == "W" {
			go a.win.Perform(system.ActionClose)
			return
		}
		if e.Name == "V" {
			gtx.Execute(clipboard.ReadCmd{Tag: a.tag})
		}
		return
	}

	// Scrollback navigation. Shift is the conventional modifier for this.
	if e.Modifiers.Contain(key.ModShift) {
		if e.Name == key.NamePageUp {
			a.scrollUp(a.rows - 1)
			return
		}
		if e.Name == key.NamePageDown {
			a.scrollUp(-(a.rows - 1))
			return
		}
		if e.Name == key.NameHome {
			a.scrollUp(a.sess.ScrollbackLen())
			return
		}
		if e.Name == key.NameEnd {
			a.scrollUp(-a.scrollOffset)
			return
		}
	}

	k, r := mapKey(e.Name)
	if k == input.KeyNone {
		return
	}
	if k == input.KeyRune && !e.Modifiers.Contain(key.ModCtrl) {
		// Plain and Option-composed text arrives through key.EditEvent.
		return
	}
	if k == input.KeyRune && r >= 'A' && r <= 'Z' && !e.Modifiers.Contain(key.ModShift) {
		r = unicode.ToLower(r)
	}

	if data := input.Encode(k, r, convertMods(e.Modifiers), a.sess.Modes()); len(data) > 0 {
		a.write(data)
	}
}

func (a *appState) handlePointer(gtx layout.Context, ev pointer.Event) {
	cols, rows := a.sess.Size()
	x := int(ev.Position.X) / max(a.cellW, 1)
	y := int(ev.Position.Y) / max(a.cellH, 1)
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	if x >= cols {
		x = cols - 1
	}
	if y >= rows {
		y = rows - 1
	}

	modes := a.sess.Modes()
	mods := convertMods(ev.Modifiers)

	switch ev.Kind {
	case pointer.Scroll:
		if modes.MouseMode != vt.MouseOff {
			a.wheelAccum += ev.Scroll.Y
			steps := int(a.wheelAccum)
			a.wheelAccum -= float32(steps)
			button := input.MouseWheelDown
			if steps < 0 {
				button = input.MouseWheelUp
				steps = -steps
			}
			for i := 0; i < steps; i++ {
				a.sendMouse(input.MouseEvent{X: x, Y: y, Button: button, Action: input.MousePress, Mods: mods}, modes)
			}
			return
		}
		a.wheelAccum += ev.Scroll.Y * 3
		steps := int(a.wheelAccum)
		a.wheelAccum -= float32(steps)
		a.scrollUp(-steps)

	case pointer.Press:
		gtx.Execute(key.FocusCmd{Tag: a.tag})
		a.lastMouseButton = buttonFromButtons(ev.Buttons)
		a.sendMouse(input.MouseEvent{X: x, Y: y, Button: a.lastMouseButton, Action: input.MousePress, Mods: mods}, modes)

	case pointer.Release:
		b := a.lastMouseButton
		a.lastMouseButton = input.MouseNone
		a.sendMouse(input.MouseEvent{X: x, Y: y, Button: b, Action: input.MouseRelease, Mods: mods}, modes)

	case pointer.Drag, pointer.Move:
		b := buttonFromButtons(ev.Buttons)
		if b == input.MouseNone {
			b = a.lastMouseButton
		}
		a.sendMouse(input.MouseEvent{X: x, Y: y, Button: b, Action: input.MouseMotion, Mods: mods}, modes)

	case pointer.Cancel, pointer.Enter, pointer.Leave:
		// No reporting for these yet.
	}
}

func (a *appState) sendMouse(ev input.MouseEvent, modes vt.Modes) {
	if data := input.EncodeMouse(ev, modes); len(data) > 0 {
		a.writeRaw(data)
	}
}

func (a *appState) handleTransfer(ev transfer.DataEvent) {
	if ev.Type != "application/text" {
		return
	}
	rc := ev.Open()
	if rc == nil {
		return
	}
	defer func() {
		_ = rc.Close()
	}()
	data, err := io.ReadAll(io.LimitReader(rc, maxPasteSize+1))
	if err != nil {
		slog.Debug("clipboard read", "err", err)
		return
	}
	if len(data) > maxPasteSize {
		data = data[:maxPasteSize]
	}
	a.write(input.EncodePaste(string(data), a.sess.Modes().BracketedPaste))
}

func (a *appState) handleEvents(events []vt.Event) {
	for _, ev := range events {
		if ev.Kind == vt.EventBell {
			slog.Debug("bell")
		}
	}
}

// write sends input and returns to the live screen. Mouse reports and focus
// events use writeRaw so they do not disturb the viewport.
func (a *appState) write(p []byte) {
	if len(p) == 0 {
		return
	}
	if a.scrollOffset != 0 {
		a.scrollOffset = 0
		a.viewportDirty = true
	}
	a.writeRaw(p)
}

func (a *appState) writeRaw(p []byte) {
	if len(p) == 0 {
		return
	}
	if err := a.sess.Write(p); err != nil {
		slog.Debug("write", "err", err)
	}
}

// scrollUp moves the viewport n lines toward older content.
func (a *appState) scrollUp(n int) {
	if n == 0 {
		return
	}
	maxOffset := a.sess.ScrollbackLen()
	next := a.scrollOffset + n
	if next < 0 {
		next = 0
	}
	if next > maxOffset {
		next = maxOffset
	}
	if next != a.scrollOffset {
		a.scrollOffset = next
		a.viewportDirty = true
		a.win.Invalidate()
	}
}

func buttonFromButtons(b pointer.Buttons) input.MouseButton {
	switch {
	case b.Contain(pointer.ButtonPrimary):
		return input.MouseLeft
	case b.Contain(pointer.ButtonTertiary):
		return input.MouseMiddle
	case b.Contain(pointer.ButtonSecondary):
		return input.MouseRight
	default:
		return input.MouseNone
	}
}

func blinkPhase(now time.Time) bool {
	return (now.UnixNano()/int64(blinkHalf))%2 == 0
}

func nextBlink(now time.Time) time.Time {
	n := now.UnixNano()/int64(blinkHalf) + 1
	return time.Unix(0, n*int64(blinkHalf))
}

func convertMods(m key.Modifiers) input.Mods {
	var out input.Mods
	if m.Contain(key.ModCtrl) {
		out |= input.Ctrl
	}
	if m.Contain(key.ModAlt) {
		out |= input.Alt
	}
	if m.Contain(key.ModShift) {
		out |= input.Shift
	}
	if m.Contain(key.ModCommand) || m.Contain(key.ModSuper) {
		out |= input.Super
	}
	return out
}

func mapKey(name key.Name) (input.Key, rune) {
	switch name {
	case key.NameReturn, key.NameEnter:
		return input.KeyEnter, 0
	case key.NameTab:
		return input.KeyTab, 0
	case key.NameDeleteBackward:
		return input.KeyBackspace, 0
	case key.NameEscape:
		return input.KeyEscape, 0
	case key.NameDeleteForward:
		return input.KeyDelete, 0
	case key.NameHome:
		return input.KeyHome, 0
	case key.NameEnd:
		return input.KeyEnd, 0
	case key.NamePageUp:
		return input.KeyPageUp, 0
	case key.NamePageDown:
		return input.KeyPageDown, 0
	case key.NameUpArrow:
		return input.KeyUp, 0
	case key.NameDownArrow:
		return input.KeyDown, 0
	case key.NameLeftArrow:
		return input.KeyLeft, 0
	case key.NameRightArrow:
		return input.KeyRight, 0
	case key.NameF1:
		return input.KeyF1, 0
	case key.NameF2:
		return input.KeyF2, 0
	case key.NameF3:
		return input.KeyF3, 0
	case key.NameF4:
		return input.KeyF4, 0
	case key.NameF5:
		return input.KeyF5, 0
	case key.NameF6:
		return input.KeyF6, 0
	case key.NameF7:
		return input.KeyF7, 0
	case key.NameF8:
		return input.KeyF8, 0
	case key.NameF9:
		return input.KeyF9, 0
	case key.NameF10:
		return input.KeyF10, 0
	case key.NameF11:
		return input.KeyF11, 0
	case key.NameF12:
		return input.KeyF12, 0
	case key.NameSpace:
		return input.KeyRune, ' '
	case key.NameCtrl, key.NameShift, key.NameAlt, key.NameSuper, key.NameCommand, key.NameBack:
		return input.KeyNone, 0
	}
	runes := []rune(string(name))
	if len(runes) == 1 {
		return input.KeyRune, runes[0]
	}
	return input.KeyNone, 0
}

// anyMods allows every modifier in explicit key filters.
const anyMods = key.ModShift | key.ModCtrl | key.ModAlt | key.ModShortcut | key.ModSuper

// inputFilters registers a focused catch-all for printable keys, explicit
// filters for keys with platform side effects, pointer input, and clipboard
// transfers.
func inputFilters(tag event.Tag) []event.Filter {
	special := []key.Name{
		key.NameTab,
		key.NameReturn,
		key.NameEnter,
		key.NameEscape,
		key.NameDeleteBackward,
		key.NameDeleteForward,
		key.NameHome,
		key.NameEnd,
		key.NamePageUp,
		key.NamePageDown,
		key.NameUpArrow,
		key.NameDownArrow,
		key.NameLeftArrow,
		key.NameRightArrow,
		key.NameSpace,
		key.NameF1,
		key.NameF2,
		key.NameF3,
		key.NameF4,
		key.NameF5,
		key.NameF6,
		key.NameF7,
		key.NameF8,
		key.NameF9,
		key.NameF10,
		key.NameF11,
		key.NameF12,
	}
	filters := make([]event.Filter, 0, len(special)+4)
	filters = append(filters, key.FocusFilter{Target: tag})
	for _, name := range special {
		filters = append(filters, key.Filter{Focus: tag, Name: name, Optional: anyMods})
	}
	filters = append(filters, key.Filter{Focus: tag, Optional: anyMods})
	filters = append(filters, pointer.Filter{
		Target:  tag,
		Kinds:   pointer.Press | pointer.Release | pointer.Move | pointer.Drag | pointer.Scroll,
		ScrollX: pointer.ScrollRange{Min: -1 << 30, Max: 1 << 30},
		ScrollY: pointer.ScrollRange{Min: -1 << 30, Max: 1 << 30},
	})
	filters = append(filters, transfer.TargetFilter{Target: tag, Type: "application/text"})
	return filters
}
