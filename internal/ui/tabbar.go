package ui

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"log/slog"
	"slices"
	"sync"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	"github.com/kiltum/term/vt"
)

// tabBarCache keeps the last rendered tab strip. The strip changes only when a
// tab, title, size or style changes, so steady-state frames reuse the image.
type tabBarCache struct {
	img      *image.RGBA
	width    int
	height   int
	active   int
	offset   int
	fontPx   int
	bg       color.NRGBA
	fg       color.NRGBA
	activeBG color.NRGBA
	accent   color.NRGBA
	labels   []string
	valid    bool
}

// tabBarStyle is the resolved appearance of one tab strip frame. face is set
// only when the strip is redrawn.
type tabBarStyle struct {
	bg       color.NRGBA
	fg       color.NRGBA
	activeBG color.NRGBA
	accent   color.NRGBA
	fontPx   int
	face     font.Face
}

var (
	tabFontOnce sync.Once
	tabFont     *opentype.Font
	tabFontErr  error
)

// loadTabFont parses the embedded Go Mono font used when no tab bar font is
// configured.
func loadTabFont() (*opentype.Font, error) {
	tabFontOnce.Do(func() {
		tabFont, tabFontErr = opentype.Parse(gomono.TTF)
	})
	return tabFont, tabFontErr
}

// loadedTabFont parses the configured tab bar font once. Empty FontData
// inherits the embedded Go Mono.
func (a *appState) loadedTabFont() (*opentype.Font, error) {
	if a.tabFontReady {
		return a.tabFont, a.tabFontErr
	}
	a.tabFontReady = true
	data := a.opts.TabBar.FontData
	if len(data) == 0 {
		a.tabFont, a.tabFontErr = loadTabFont()
		return a.tabFont, a.tabFontErr
	}
	coll, err := opentype.ParseCollection(data)
	if err != nil {
		a.tabFontErr = fmt.Errorf("tab bar font: %w", err)
		return nil, a.tabFontErr
	}
	index := a.opts.TabBar.FontIndex
	if index < 0 || index >= coll.NumFonts() {
		a.tabFontErr = fmt.Errorf("tab bar font index %d out of range (%d face(s))", index, coll.NumFonts())
		return nil, a.tabFontErr
	}
	a.tabFont, a.tabFontErr = coll.Font(index)
	return a.tabFont, a.tabFontErr
}

// tabFace creates a face at px device pixels. The caller closes it after
// drawing; nil is returned when the font is unusable, in which case labels are
// skipped but the strip chrome still renders.
func (a *appState) tabFace(px int) font.Face {
	f, err := a.loadedTabFont()
	if err != nil {
		slog.Warn("tab bar font", "err", err)
		return nil
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{
		Size:    float64(px),
		DPI:     72,
		Hinting: font.HintingFull,
	})
	if err != nil {
		slog.Warn("tab bar font face", "err", err)
		return nil
	}
	return face
}

// tabBarFontPx resolves the label size in device pixels. Zero in the config
// derives it from the bar height.
func (a *appState) tabBarFontPx(gtx layout.Context) int {
	if size := a.opts.TabBar.FontSize; size > 0 {
		return max(6, gtx.Sp(size))
	}
	return max(9, int(float64(a.tabBarH)*0.55))
}

func chromeBackground(c vt.Color) color.NRGBA {
	if c.Mode == vt.ColorRGB {
		return color.NRGBA{R: c.R, G: c.G, B: c.B, A: 255}
	}
	return color.NRGBA{R: 0x1a, G: 0x1a, B: 0x1a, A: 255}
}

func chromeForeground(c vt.Color) color.NRGBA {
	if c.Mode == vt.ColorRGB {
		return color.NRGBA{R: c.R, G: c.G, B: c.B, A: 255}
	}
	return color.NRGBA{R: 0xe5, G: 0xe5, B: 0xe5, A: 255}
}

func blend(c color.NRGBA, other color.NRGBA, t float64) color.NRGBA {
	mix := func(a, b uint8) uint8 {
		return uint8(float64(a)*(1-t) + float64(b)*t + 0.5)
	}
	return color.NRGBA{R: mix(c.R, other.R), G: mix(c.G, other.G), B: mix(c.B, other.B), A: 255}
}

func tabLabels(tabs []*tabState) []string {
	labels := make([]string, len(tabs))
	for i, t := range tabs {
		if t.active != nil && t.active.title != "" {
			labels[i] = t.active.title
			continue
		}
		labels[i] = "Terminal"
	}
	return labels
}

// tabBarStyle resolves theme and config overrides. The face is left nil so a
// cached strip does not allocate a font face every frame.
func (a *appState) tabBarStyle(gtx layout.Context) tabBarStyle {
	bg := chromeBackground(a.opts.BackgroundColor)
	if c := a.opts.TabBar.Background; c.Mode == vt.ColorRGB {
		bg = color.NRGBA{R: c.R, G: c.G, B: c.B, A: 255}
	}
	fg := chromeForeground(a.opts.ForegroundColor)
	if c := a.opts.TabBar.Foreground; c.Mode == vt.ColorRGB {
		fg = color.NRGBA{R: c.R, G: c.G, B: c.B, A: 255}
	}
	activeBG := blend(bg, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 255}, 0.10)
	if c := a.opts.TabBar.ActiveBackground; c.Mode == vt.ColorRGB {
		activeBG = color.NRGBA{R: c.R, G: c.G, B: c.B, A: 255}
	}
	accent := color.NRGBA{R: 0x3b, G: 0x82, B: 0xf6, A: 255}
	if c := a.opts.SelectionColor; c.Mode == vt.ColorRGB {
		accent = color.NRGBA{R: c.R, G: c.G, B: c.B, A: 255}
	}
	if c := a.opts.TabBar.Accent; c.Mode == vt.ColorRGB {
		accent = color.NRGBA{R: c.R, G: c.G, B: c.B, A: 255}
	}
	return tabBarStyle{
		bg:       bg,
		fg:       fg,
		activeBG: activeBG,
		accent:   accent,
		fontPx:   a.tabBarFontPx(gtx),
	}
}

// tabWidth returns the device-pixel width of one tab. Tabs share the window
// width until they would exceed the height-derived cap, then stop shrinking at
// a legible minimum and overflow into the horizontal scroll.
func tabWidth(width, height, count int) int {
	if count <= 0 {
		return 0
	}
	tabW := width / count
	if capW := height * 9; tabW > capW {
		tabW = capW
	}
	if tabW < 24 {
		tabW = 24
	}
	return tabW
}

// maxTabOffset is the largest scroll offset that still shows the last tab
// flush with the right edge.
func (a *appState) maxTabOffset(width int) int {
	n := len(a.tabs)
	if n == 0 || width <= 0 {
		return 0
	}
	total := tabWidth(width, a.tabBarH, n) * n
	return max(0, total-width)
}

// clampTabOffset keeps the strip scroll inside its content after tabs are
// added or closed and after a resize.
func (a *appState) clampTabOffset(width int) {
	a.tabOffset = min(max(a.tabOffset, 0), a.maxTabOffset(width))
}

// revealActiveTab scrolls the strip so the active tab is fully visible. It only
// does work when the active tab, tab count, bar height or width changed, so a
// manual wheel scroll away from the active tab is not undone every frame.
func (a *appState) revealActiveTab(width int) {
	n := len(a.tabs)
	if n == 0 || width <= 0 || a.tabBarH <= 0 {
		return
	}
	if a.tabRevealTab == a.activeTab && a.tabRevealCount == n &&
		a.tabRevealWidth == width && a.tabRevealHeight == a.tabBarH {
		return
	}
	tabW := tabWidth(width, a.tabBarH, n)
	if tabW > 0 {
		start := a.activeTab * tabW
		end := start + tabW
		if start < a.tabOffset {
			a.tabOffset = start
		} else if end > a.tabOffset+width {
			a.tabOffset = end - width
		}
	}
	a.clampTabOffset(width)
	a.tabRevealTab = a.activeTab
	a.tabRevealCount = n
	a.tabRevealWidth = width
	a.tabRevealHeight = a.tabBarH
}

// scrollTabBar handles a wheel event over the tab strip. A notch scrolls one
// tab; horizontal trackpad deltas are honored as-is.
func (a *appState) scrollTabBar(gtx layout.Context, ev pointer.Event) {
	width := gtx.Constraints.Max.X
	if width <= 0 || len(a.tabs) == 0 {
		return
	}
	delta := ev.Scroll.Y
	if ev.Scroll.X != 0 {
		delta = ev.Scroll.X
	}
	steps, rest := accumulateScroll(a.tabWheelAccum, delta, scrollUnitsPerNotch)
	a.tabWheelAccum = rest
	if steps == 0 {
		return
	}
	step := tabWidth(width, a.tabBarH, len(a.tabs))
	if step <= 0 {
		return
	}
	a.tabOffset += steps * step
	a.clampTabOffset(width)
	// The user chose this offset; do not auto-reveal the active tab next frame.
	a.tabRevealTab = a.activeTab
	a.tabRevealCount = len(a.tabs)
	a.tabRevealWidth = width
	a.tabRevealHeight = a.tabBarH
	if a.win != nil {
		a.win.Invalidate()
	}
}

// paintTabBar composites the tab strip at the top of the window.
func (a *appState) paintTabBar(gtx layout.Context, width int) {
	if a.tabBarH <= 0 || width <= 0 || len(a.tabs) == 0 {
		return
	}
	a.clampTabOffset(width)
	labels := tabLabels(a.tabs)
	style := a.tabBarStyle(gtx)
	cache := &a.tabBar
	needs := !cache.valid || cache.width != width || cache.height != a.tabBarH ||
		cache.active != a.activeTab || cache.offset != a.tabOffset ||
		cache.fontPx != style.fontPx ||
		cache.bg != style.bg || cache.fg != style.fg ||
		cache.activeBG != style.activeBG || cache.accent != style.accent ||
		!slices.Equal(cache.labels, labels)
	if needs {
		style.face = a.tabFace(style.fontPx)
		cache.img = renderTabBar(width, a.tabBarH, labels, a.activeTab, style, a.tabOffset)
		if style.face != nil {
			_ = style.face.Close()
		}
		cache.width, cache.height = width, a.tabBarH
		cache.active = a.activeTab
		cache.offset = a.tabOffset
		cache.fontPx = style.fontPx
		cache.bg, cache.fg = style.bg, style.fg
		cache.activeBG, cache.accent = style.activeBG, style.accent
		cache.labels = slices.Clone(labels)
		cache.valid = true
	}
	paint.NewImageOp(cache.img).Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

// renderTabBar draws the strip with a horizontal scroll offset. Tabs are
// positioned at i*tabW-offset, so the image edges clip naturally.
func renderTabBar(width, height int, labels []string, active int, style tabBarStyle, offset int) *image.RGBA {
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	bg, fg := style.bg, style.fg
	activeBG, accent := style.activeBG, style.accent
	inactive := blend(bg, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 255}, 0.035)
	draw.Draw(img, img.Bounds(), image.NewUniform(inactive), image.Point{}, draw.Src)
	if len(labels) == 0 {
		return img
	}
	tabW := tabWidth(width, height, len(labels))
	if tabW <= 0 {
		return img
	}
	offset = min(max(offset, 0), max(0, tabW*len(labels)-width))
	pad := max(6, height/4)
	face := style.face
	bounds := img.Bounds()
	paintRect := func(r image.Rectangle, c color.NRGBA) {
		if r = r.Intersect(bounds); !r.Empty() {
			draw.Draw(img, r, image.NewUniform(c), image.Point{}, draw.Src)
		}
	}
	for i, label := range labels {
		x := i*tabW - offset
		if x >= width {
			break
		}
		end := min(x+tabW, width)
		if end <= 0 {
			continue
		}
		if i == active {
			paintRect(image.Rect(x, 0, end, height), activeBG)
			bar := max(2, height/13)
			paintRect(image.Rect(x, height-bar, end, height), accent)
		}
		if i > 0 {
			paintRect(image.Rect(x, 0, x+1, height), bg)
		}
		if face == nil {
			continue
		}
		labelColor := fg
		if i != active {
			labelColor = blend(fg, bg, 0.35)
		}
		drawer := font.Drawer{
			Dst:  img,
			Src:  image.NewUniform(labelColor),
			Face: face,
		}
		maxW := end - x - 2*pad
		text := label
		for len(text) > 0 && drawer.MeasureString(text).Round() > maxW {
			r := []rune(text)
			if len(r) <= 1 {
				text = ""
				break
			}
			text = string(r[:len(r)-1])
		}
		if text == "" {
			continue
		}
		m := face.Metrics()
		ascent := m.Ascent.Ceil()
		descent := m.Descent.Ceil()
		baseline := (height-(ascent+descent))/2 + ascent
		drawer.Dot = fixed.P(x+pad, baseline)
		drawer.DrawString(text)
	}
	return img
}

// tabAt maps a window x coordinate in the tab bar to a tab index, accounting
// for the horizontal scroll offset.
func (a *appState) tabAt(x, width int) int {
	n := len(a.tabs)
	if n == 0 || width <= 0 || x < 0 {
		return -1
	}
	x += a.tabOffset
	if x < 0 {
		return -1
	}
	tabW := tabWidth(width, a.tabBarH, n)
	if tabW <= 0 {
		return -1
	}
	idx := x / tabW
	if idx >= n {
		return -1
	}
	return idx
}

// fillContent paints the window background, the optional background image and
// the pane-divider color behind the terminal grids. The image covers the whole
// content rectangle, including padding; dividers are painted only in the gaps
// between split panes so padding is not tinted.
func (a *appState) fillContent(gtx layout.Context, content image.Rectangle) {
	bg := chromeBackground(a.opts.BackgroundColor)
	paint.Fill(gtx.Ops, bg)
	a.paintBackground(gtx, content)
	divider := blend(bg, chromeForeground(a.opts.ForegroundColor), 0.18)
	if tab := a.activeTabState(); tab != nil {
		a.paintDividers(gtx, tab.root, divider)
	}
}

// paintDividers fills the gap rectangles recorded by the split layout.
func (a *appState) paintDividers(gtx layout.Context, n *paneNode, c color.NRGBA) {
	if n == nil {
		return
	}
	if !n.divider.Empty() {
		stack := clip.Rect(n.divider).Push(gtx.Ops)
		paint.Fill(gtx.Ops, c)
		stack.Pop()
	}
	a.paintDividers(gtx, n.first, c)
	a.paintDividers(gtx, n.second, c)
}
