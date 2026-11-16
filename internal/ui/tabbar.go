package ui

import (
	"image"
	"image/color"
	"image/draw"
	"slices"
	"sync"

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
// tab, title, size or theme changes, so steady-state frames reuse the image.
type tabBarCache struct {
	img    *image.RGBA
	width  int
	height int
	active int
	bg     color.NRGBA
	fg     color.NRGBA
	accent color.NRGBA
	labels []string
	valid  bool
}

var (
	tabFontOnce sync.Once
	tabFont     *opentype.Font
	tabFontErr  error
)

func loadTabFont() (*opentype.Font, error) {
	tabFontOnce.Do(func() {
		tabFont, tabFontErr = opentype.Parse(gomono.TTF)
	})
	return tabFont, tabFontErr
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

// paintTabBar composites the tab strip at the top of the window.
func (a *appState) paintTabBar(gtx layout.Context, width int) {
	if a.tabBarH <= 0 || width <= 0 || len(a.tabs) == 0 {
		return
	}
	bg := chromeBackground(a.opts.BackgroundColor)
	fg := chromeForeground(a.opts.ForegroundColor)
	accent := color.NRGBA{R: 0x3b, G: 0x82, B: 0xf6, A: 255}
	if c := a.opts.SelectionColor; c.Mode == vt.ColorRGB {
		accent = color.NRGBA{R: c.R, G: c.G, B: c.B, A: 255}
	}
	labels := tabLabels(a.tabs)
	cache := &a.tabBar
	if !cache.valid || cache.width != width || cache.height != a.tabBarH ||
		cache.active != a.activeTab || cache.bg != bg || cache.fg != fg ||
		cache.accent != accent || !slices.Equal(cache.labels, labels) {
		cache.img = renderTabBar(width, a.tabBarH, labels, a.activeTab, bg, fg, accent)
		cache.width, cache.height = width, a.tabBarH
		cache.active = a.activeTab
		cache.bg, cache.fg, cache.accent = bg, fg, accent
		cache.labels = slices.Clone(labels)
		cache.valid = true
	}
	paint.NewImageOp(cache.img).Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

func renderTabBar(width, height int, labels []string, active int, bg, fg, accent color.NRGBA) *image.RGBA {
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	inactive := blend(bg, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 255}, 0.035)
	activeBG := blend(bg, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 255}, 0.10)
	draw.Draw(img, img.Bounds(), image.NewUniform(inactive), image.Point{}, draw.Src)
	if len(labels) == 0 {
		return img
	}
	tabW := width / len(labels)
	if capW := height * 9; tabW > capW {
		tabW = capW
	}
	if tabW < 24 {
		tabW = 24
	}
	pad := max(6, height/4)

	faceSize := float64(height) * 0.55
	if faceSize < 9 {
		faceSize = 9
	}
	f, err := loadTabFont()
	var face font.Face
	if err == nil {
		face, err = opentype.NewFace(f, &opentype.FaceOptions{
			Size:    faceSize,
			DPI:     72,
			Hinting: font.HintingFull,
		})
	}
	if err == nil && face != nil {
		defer func() { _ = face.Close() }()
	}
	for i, label := range labels {
		x := i * tabW
		if x >= width {
			break
		}
		end := min(x+tabW, width)
		if i == active {
			draw.Draw(img, image.Rect(x, 0, end, height), image.NewUniform(activeBG), image.Point{}, draw.Src)
			bar := max(2, height/13)
			draw.Draw(img, image.Rect(x, height-bar, end, height), image.NewUniform(accent), image.Point{}, draw.Src)
		}
		if i > 0 {
			draw.Draw(img, image.Rect(x, 0, x+1, height), image.NewUniform(bg), image.Point{}, draw.Src)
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

// tabAt maps a window x coordinate in the tab bar to a tab index.
func (a *appState) tabAt(x, width int) int {
	n := len(a.tabs)
	if n == 0 || width <= 0 || x < 0 {
		return -1
	}
	tabW := width / n
	if capW := a.tabBarH * 9; tabW > capW {
		tabW = capW
	}
	if tabW < 24 {
		tabW = 24
	}
	if tabW <= 0 {
		return -1
	}
	idx := x / tabW
	if idx >= n {
		return -1
	}
	return idx
}

// fillContent paints the window background and the pane-divider color behind
// the terminal grids. Panes cover everything except the gaps between splits.
func (a *appState) fillContent(gtx layout.Context, content image.Rectangle) {
	bg := chromeBackground(a.opts.BackgroundColor)
	paint.Fill(gtx.Ops, bg)
	divider := blend(bg, chromeForeground(a.opts.ForegroundColor), 0.18)
	stack := clip.Rect(content).Push(gtx.Ops)
	paint.Fill(gtx.Ops, divider)
	stack.Pop()
}
