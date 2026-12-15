package clientui

import (
	"image"
	"image/color"
	"image/draw"
	"log/slog"
	"strings"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"

	"github.com/kiltum/term/internal/presentation"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/themes"
	"github.com/kiltum/term/vt"
)

// themeMenuState is the Cmd+I theme overlay: a live preview list. The original
// options are kept so Escape can restore them; confirming keeps the previewed
// theme for this window and across a config reload.
type themeMenuState struct {
	names        []string
	index        int
	original     presentation.Options
	originalName string
}

// toggleThemeMenu opens the overlay, or keeps the previewed theme and closes it
// when already open.
func (st *clientState) toggleThemeMenu() {
	if st.themeMenu != nil {
		st.confirmThemeMenu()
		return
	}
	if st.picker != nil {
		return
	}
	names := themes.Names()
	if len(names) == 0 {
		return
	}
	index := st.currentThemeIndex(names)
	st.themeMenu = &themeMenuState{
		names:        names,
		index:        index,
		original:     st.opts,
		originalName: st.themeName,
	}
	slog.Debug("clientui: theme menu opened", "theme", names[index])
	st.invalidate()
}

// currentThemeIndex starts the overlay on the theme already displayed. The
// window may have come from -theme or the config, so match the applied colors
// when no name is known.
func (st *clientState) currentThemeIndex(names []string) int {
	if st.themeName != "" {
		for i, name := range names {
			if name == st.themeName {
				return i
			}
		}
	}
	for i, name := range names {
		t, err := themes.LoadBuiltin(name)
		if err != nil {
			continue
		}
		fg, fgOK := vt.ParseColor(t.Foreground)
		bg, bgOK := vt.ParseColor(t.Background)
		if fgOK && bgOK && fg == st.opts.ForegroundColor && bg == st.opts.BackgroundColor {
			return i
		}
	}
	return 0
}

func (st *clientState) moveThemeMenu(delta int) {
	m := st.themeMenu
	if m == nil || len(m.names) == 0 {
		return
	}
	m.index = (m.index + delta + len(m.names)) % len(m.names)
	st.previewTheme()
}

func (st *clientState) previewTheme() {
	m := st.themeMenu
	if m == nil || len(m.names) == 0 {
		return
	}
	t, err := themes.LoadBuiltin(m.names[m.index])
	if err != nil {
		return
	}
	st.applyThemeState(themeOptions(m.original, t))
}

// confirmThemeMenu keeps the previewed theme and closes the overlay.
func (st *clientState) confirmThemeMenu() {
	m := st.themeMenu
	if m == nil {
		return
	}
	st.previewTheme()
	st.themeName = m.names[m.index]
	slog.Debug("clientui: theme menu confirmed", "theme", st.themeName)
	st.themeMenu = nil
	st.invalidate()
}

// cancelThemeMenu restores the options in effect before the overlay opened.
func (st *clientState) cancelThemeMenu() {
	m := st.themeMenu
	if m == nil {
		return
	}
	slog.Debug("clientui: theme menu cancelled", "theme", m.originalName)
	st.themeMenu = nil
	st.themeName = m.originalName
	st.applyThemeState(m.original)
}

// applyThemeState installs theme colors without touching fonts, padding or
// other client settings, and repaints every pane from the new base palette.
func (st *clientState) applyThemeState(opts presentation.Options) {
	st.opts = opts
	st.colors = baseColors(opts)
	st.selectionColor = selectionNRGBA(opts.SelectionColor)
	st.tabBar = tabBarCache{}
	for _, p := range st.allPanes() {
		p.mirror.SetBaseColors(st.colors)
		p.damage.Full = true
		p.viewportDirty = true
	}
	// Applications querying OSC 10/11/4 should see the previewed theme.
	if st.conn != nil && st.session != 0 {
		st.send(&protocol.SetQueryBaseline{Baseline: queryBaseline(opts)})
	}
	st.invalidate()
}

// themeOptions overlays a theme's colors on the current client options. The
// config color overrides were already folded into the base theme; previewing
// another theme shows that theme's own colors.
func themeOptions(base presentation.Options, t themes.Theme) presentation.Options {
	base.ForegroundColor = themeColor(t.Foreground, base.ForegroundColor)
	base.BackgroundColor = themeColor(t.Background, base.BackgroundColor)
	base.CursorColor = themeColor(t.Cursor, base.CursorColor)
	base.SelectionColor = themeColor(t.Selection, base.SelectionColor)
	palette := vt.DefaultPalette()
	for i := 0; i < 16 && i < len(t.Palette); i++ {
		if c, ok := vt.ParseColor(t.Palette[i]); ok {
			palette[i] = c
		}
	}
	base.Palette = palette
	return base
}

func themeColor(spec string, fallback vt.Color) vt.Color {
	if c, ok := vt.ParseColor(spec); ok {
		return c
	}
	return fallback
}

// processThemeMenuEvents consumes input while the preview list is open so
// arrows and j/k do not reach the shell.
func (st *clientState) processThemeMenuEvents(gtx layout.Context, filters []event.Filter) {
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		switch ev := ev.(type) {
		case key.FocusEvent:
			st.setFocused(ev.Focus)
		case key.Event:
			if ev.State != key.Press {
				continue
			}
			switch ev.Name {
			case key.NameUpArrow:
				st.moveThemeMenu(-1)
			case key.NameDownArrow:
				st.moveThemeMenu(1)
			case key.NameHome:
				st.themeMenuJump(0)
			case key.NameEnd:
				st.themeMenuJump(len(st.themeMenu.names) - 1)
			case key.NamePageUp:
				st.moveThemeMenu(-10)
			case key.NamePageDown:
				st.moveThemeMenu(10)
			case key.NameReturn, key.NameEnter:
				st.confirmThemeMenu()
			case key.NameEscape:
				st.cancelThemeMenu()
			case key.NameLeftArrow, key.NameRightArrow, key.NameDeleteBackward,
				key.NameDeleteForward, key.NameTab, key.NameSpace, key.NameCtrl,
				key.NameShift, key.NameAlt, key.NameSuper, key.NameCommand,
				key.NameF1, key.NameF2, key.NameF3, key.NameF4, key.NameF5, key.NameF6,
				key.NameF7, key.NameF8, key.NameF9, key.NameF10, key.NameF11, key.NameF12,
				key.NameBack:
				// Reserved keys do nothing while previewing.
			default:
				if ev.Modifiers.Contain(key.ModCtrl) || ev.Modifiers.Contain(key.ModAlt) || ev.Modifiers.Contain(key.ModCommand) {
					continue
				}
				switch strings.ToLower(string(ev.Name)) {
				case "k":
					st.moveThemeMenu(-1)
				case "j":
					st.moveThemeMenu(1)
				}
			}
		case key.EditEvent:
			// Text input is swallowed while previewing.
		default:
			// Pointer and other events are swallowed while previewing.
		}
	}
}

func (st *clientState) themeMenuJump(index int) {
	m := st.themeMenu
	if m == nil || index < 0 || index >= len(m.names) {
		return
	}
	m.index = index
	st.previewTheme()
}

// drawThemeMenu paints the compact theme list on the right side of the window.
func (st *clientState) drawThemeMenu(gtx layout.Context) {
	m := st.themeMenu
	size := gtx.Constraints.Max
	if m == nil || len(m.names) == 0 || size.X < 1 || size.Y < 1 {
		return
	}
	style := st.tabStyle()
	px := max(11, int(float64(size.Y)*0.02))
	face := st.ensurePreviewFace(px)
	if face == nil {
		return
	}
	rowH := max(20, px+8)
	const pad, margin = 12, 16
	maxRows := (size.Y - 2*margin - 2*pad - 2*rowH) / rowH
	if maxRows < 1 {
		maxRows = 1
	}
	visible := min(len(m.names), maxRows)
	start := m.index - visible/2
	if start < 0 {
		start = 0
	}
	if start > len(m.names)-visible {
		start = len(m.names) - visible
	}
	// A little wider than the old 320 px: room for five more characters.
	panelW := min(320+font.MeasureString(face, "00000").Ceil(), size.X-2*margin)
	panelH := pad*2 + rowH + visible*rowH + rowH
	if panelW <= 0 || panelH <= 0 {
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
	drawText("Theme", pad, pad+ascent, style.fg)
	for i := 0; i < visible; i++ {
		rowY := pad + rowH + i*rowH
		row := image.Rect(pad, rowY, panelW-pad, rowY+rowH)
		idx := start + i
		if idx == m.index {
			draw.Draw(img, row, image.NewUniform(style.activeBG), image.Point{}, draw.Src)
			draw.Draw(img, image.Rect(row.Min.X, row.Min.Y, row.Min.X+3, row.Max.Y),
				image.NewUniform(style.accent), image.Point{}, draw.Src)
		}
		label := m.names[idx]
		if label == st.themeName {
			label += "  *"
		}
		text := truncateText(face, label, row.Dx()-8)
		drawText(text, row.Min.X+8, rowY+(rowH-ascent-descent)/2+ascent, style.fg)
	}
	hint := "↑/↓ preview   Enter keep   Esc cancel"
	drawText(truncateText(face, hint, panelW-2*pad), pad, panelH-pad-descent, blend(style.fg, style.bg, 0.30))

	x := size.X - panelW - margin
	y := (size.Y - panelH) / 2
	stack := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
	defer stack.Pop()
	paint.NewImageOp(img).Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}
