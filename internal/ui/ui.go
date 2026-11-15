// Package ui is the Gio application shell: window, input, and presentation.
package ui

import (
	"log/slog"
	"unicode"

	"gioui.org/app"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/kiltum/term/internal/input"
	"github.com/kiltum/term/internal/render"
	"github.com/kiltum/term/internal/session"
	"github.com/kiltum/term/vt"
)

// Options configures the main window.
type Options struct {
	Title    string
	FontSize unit.Sp
	Width    unit.Dp
	Height   unit.Dp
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

	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-sess.Damage():
				slog.Debug("session damage")
				w.Invalidate()
			case <-sess.Done():
				slog.Debug("session done")
				w.Invalidate()
				return
			}
		}
	}()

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

	focusTag := new(int)
	filters := keyFilters(focusTag)

	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			return e.Err

		case app.FrameEvent:
			slog.Debug("frame", "size", e.Size)
			gtx := app.NewContext(&ops, e)

			// Register the focus tag and input hint, then request focus.
			// Without a focused tag, Gio drops key.EditEvent and the platform
			// beeps on command keys such as Return and Tab.
			event.Op(gtx.Ops, focusTag)
			key.InputHintOp{Tag: focusTag, Hint: key.HintAny}.Add(gtx.Ops)
			if !gtx.Focused(focusTag) {
				gtx.Execute(key.FocusCmd{Tag: focusTag})
			}
			processEvents(gtx, sess, w, filters)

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
			}

			cellW, cellH := rnd.CellSize()
			size := gtx.Constraints.Max
			cols := size.X / cellW
			rows := size.Y / cellH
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
			}
			rnd.Resize(size.X, size.Y)

			title := opts.Title
			sess.WithScreen(func(sc *vt.Screen) {
				rnd.Draw(sc, sc.TakeDamage())
				if t := sc.Title(); t != "" {
					title = t
				}
				// Application-level side effects (clipboard, notifications)
				// are intentionally not acted on in M2.
				_ = sc.DrainEvents()
			})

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

// anyMods allows every modifier in explicit key filters.
const anyMods = key.ModShift | key.ModCtrl | key.ModAlt | key.ModShortcut | key.ModSuper

// keyFilters registers a focused catch-all for printable keys and explicit
// filters for special keys. Gio requires explicit filters for keys with
// platform side effects (Tab, Return, arrows, function keys); an empty Name
// matches every other key.
func keyFilters(tag event.Tag) []event.Filter {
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
	filters := make([]event.Filter, 0, len(special)+2)
	filters = append(filters, key.FocusFilter{Target: tag})
	for _, name := range special {
		filters = append(filters, key.Filter{Focus: tag, Name: name, Optional: anyMods})
	}
	filters = append(filters, key.Filter{Focus: tag, Optional: anyMods})
	return filters
}

func processEvents(gtx layout.Context, sess *session.Session, w *app.Window, filters []event.Filter) {
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		switch ev := ev.(type) {
		case key.FocusEvent:
			slog.Debug("focus", "focused", ev.Focus)
		case key.EditEvent:
			if ev.Text != "" {
				slog.Debug("text input", "bytes", len(ev.Text))
				if err := sess.Write(input.EncodeText(ev.Text)); err != nil {
					slog.Debug("write text", "err", err)
				}
			}
		case key.Event:
			slog.Debug("key", "name", ev.Name, "mods", ev.Modifiers, "state", ev.State)
			handleKey(sess, w, ev)
		}
	}
}

func handleKey(sess *session.Session, w *app.Window, e key.Event) {
	if e.State != key.Press {
		return
	}
	if e.Modifiers.Contain(key.ModCommand) {
		if e.Name == "Q" || e.Name == "W" {
			go w.Perform(system.ActionClose)
		}
		return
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

	if data := input.Encode(k, r, convertMods(e.Modifiers), sess.Modes()); len(data) > 0 {
		if err := sess.Write(data); err != nil {
			slog.Debug("write key", "err", err)
		}
	}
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
