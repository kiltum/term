package clientui

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"log/slog"
	"slices"
	"strings"
	"time"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/platform"
	"github.com/kiltum/term/internal/presentation"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/render"
	"github.com/kiltum/term/internal/selection"
	"github.com/kiltum/term/vt"
)

const (
	blinkHalf = 500 * time.Millisecond
	// syncSafety bounds how long synchronized output may hold a frame when an
	// application never resets mode 2026.
	syncSafety = time.Second
	// defaultTabBarHeight is the tab strip height in dp when more than one tab
	// is open.
	defaultTabBarHeight = 26
	maxFontPx           = 400
)

// colorGlyphFunc rasterises one emoji cluster into a width x height image.
type colorGlyphFunc func(text string, width, height int) (image.Image, bool)

// makeColorGlyph wraps the platform rasteriser unless the caller supplied one.
func makeColorGlyph(opts presentation.Options) colorGlyphFunc {
	if opts.ColorGlyph != nil {
		return opts.ColorGlyph
	}
	family := opts.EmojiFont
	return func(text string, width, height int) (image.Image, bool) {
		return platform.ColorGlyph(text, width, height, family)
	}
}

func rgbOf(c vt.Color) (uint8, uint8, uint8, bool) {
	if c.Mode == vt.ColorRGB {
		return c.R, c.G, c.B, true
	}
	return 0, 0, 0, false
}

func chromeBackground(c vt.Color) color.NRGBA {
	if r, g, b, ok := rgbOf(c); ok {
		return color.NRGBA{R: r, G: g, B: b, A: 255}
	}
	return color.NRGBA{R: 0x1a, G: 0x1a, B: 0x1a, A: 255}
}

func chromeForeground(c vt.Color) color.NRGBA {
	if r, g, b, ok := rgbOf(c); ok {
		return color.NRGBA{R: r, G: g, B: b, A: 255}
	}
	return color.NRGBA{R: 0xe5, G: 0xe5, B: 0xe5, A: 255}
}

func selectionNRGBA(c vt.Color) color.NRGBA {
	if r, g, b, ok := rgbOf(c); ok {
		return color.NRGBA{R: r, G: g, B: b, A: 255}
	}
	return color.NRGBA{}
}

// baseColors resolves the client-side base theme used to fill the parts of a
// pane the core has not overridden.
func baseColors(opts presentation.Options) client.Colors {
	bg := chromeBackground(opts.BackgroundColor)
	fg := chromeForeground(opts.ForegroundColor)
	palette := opts.Palette
	if palette == (vt.Palette{}) {
		palette = vt.DefaultPalette()
	}
	cursor := opts.CursorColor
	if cursor == (vt.Color{}) {
		cursor = opts.ForegroundColor
	}
	return client.Colors{
		BaseFG:      fgToVT(fg),
		BaseBG:      fgToVT(bg),
		BaseCursor:  cursor,
		BasePalette: palette,
	}
}

func fgToVT(c color.NRGBA) vt.Color { return vt.RGBColor(c.R, c.G, c.B) }

// queryBaseline is the controller's answer to application color queries. It
// mirrors baseColors: the configured foreground/background and the default
// xterm palette.
func queryBaseline(opts presentation.Options) protocol.QueryBaseline {
	bg := chromeBackground(opts.BackgroundColor)
	fg := chromeForeground(opts.ForegroundColor)
	palette := opts.Palette
	if palette == (vt.Palette{}) {
		palette = vt.DefaultPalette()
	}
	cursor := opts.CursorColor
	if cursor == (vt.Color{}) {
		cursor = opts.ForegroundColor
	}
	q := protocol.QueryBaseline{
		Foreground: protocol.RGB{R: fg.R, G: fg.G, B: fg.B},
		Background: protocol.RGB{R: bg.R, G: bg.G, B: bg.B},
		Cursor:     protocol.RGB{R: cursor.R, G: cursor.G, B: cursor.B},
		// DECSCUSR parameter: 1/2 block, 3/4 underline, 5/6 bar; odd blinks.
		CursorStyle: uint8(opts.CursorStyle)*2 + 1,
		CursorBlink: opts.CursorBlink,
	}
	if !opts.CursorBlink {
		q.CursorStyle++
	}
	for i := range palette {
		c := palette[i]
		q.Palette[i] = protocol.RGB{R: c.R, G: c.G, B: c.B}
	}
	return q
}

func blend(a, b color.NRGBA, t float64) color.NRGBA {
	mix := func(x, y uint8) uint8 {
		return uint8(float64(x)*(1-t) + float64(y)*t + 0.5)
	}
	return color.NRGBA{R: mix(a.R, b.R), G: mix(a.G, b.G), B: mix(a.B, b.B), A: 255}
}

// paneFontPx resolves the focused pane's device-pixel font size. The
// configured size is shared; fontZoom is per pane.
func paneFontPx(gtx layout.Context, opts presentation.Options, p *paneState) int {
	zoom := 0
	if p != nil {
		zoom = p.fontZoom
	}
	px := gtx.Sp(opts.FontSize) + zoom
	if px < 6 {
		px = 6
	}
	if px > maxFontPx {
		px = maxFontPx
	}
	return px
}

// ensureRenderer creates or recreates p's renderer for px device pixels. A
// failed rebuild keeps the previous renderer; a failure with no renderer is a
// startup error.
func (st *clientState) ensureRenderer(p *paneState, px int) error {
	if p.rnd != nil && p.renderPx == px {
		return nil
	}
	fontData := st.opts.FontData
	fontIndex := st.opts.FontIndex
	boldFont := st.opts.FontBold
	italicFont := st.opts.FontItalic
	boldItalicFont := st.opts.FontBoldItalic
	if p.fontSet {
		fontData = p.fontData
		fontIndex = p.fontIndex
		boldFont = render.StyleFont{}
		italicFont = render.StyleFont{}
		boldItalicFont = render.StyleFont{}
	}
	rnd, err := render.NewWithOptions(render.Options{
		FontPx:         px,
		FontData:       fontData,
		FontIndex:      fontIndex,
		BoldFont:       boldFont,
		ItalicFont:     italicFont,
		BoldItalicFont: boldItalicFont,
		FallbackFonts:  st.opts.FallbackFonts,
		ColorGlyph:     st.colorGlyph,
		Ligatures:      st.opts.Ligatures,
		Invalidate:     st.invalidate,
		LineHeight:     st.opts.LineHeight,
	})
	if err != nil {
		if p.rnd == nil {
			return err
		}
		slog.Warn("clientui: renderer rebuild failed; keeping previous", "err", err, "font_px", px)
		p.renderPx = px
		p.viewportDirty = true
		return nil
	}
	old := p.rnd
	p.rnd = rnd
	p.renderPx = px
	p.viewportDirty = true
	if old != nil {
		_ = old.Close()
	}
	return nil
}

// invalidate wakes the Gio window from a background goroutine. It is safe after
// the window has closed.
func (st *clientState) invalidate() {
	select {
	case <-st.done:
		return
	default:
	}
	if st.win != nil {
		st.win.Invalidate()
	}
}

// draw paints the content background, the active tab's panes and the tab bar.
func (st *clientState) draw(gtx layout.Context) {
	paint.Fill(gtx.Ops, chromeBackground(st.opts.BackgroundColor))
	st.paintBackground(gtx, st.bgRect)
	if st.picker != nil {
		st.drawPicker(gtx)
		st.paintBellFlash(gtx)
		st.paintBroadcastBorder(gtx)
		return
	}
	tab := st.activeTabState()
	if tab == nil {
		st.paintBroadcastBorder(gtx)
		return
	}
	for _, p := range tab.panes() {
		st.drawPane(gtx, p, st.focused && p == tab.active)
	}
	for _, p := range tab.panes() {
		if p.pointerShape == "" || p.rect.Empty() {
			continue
		}
		shape := pointerCursor(p.pointerShape)
		if shape == pointer.CursorDefault {
			continue
		}
		stack := clip.Rect(p.rect).Push(gtx.Ops)
		shape.Add(gtx.Ops)
		stack.Pop()
	}
	st.paintTabBar(gtx)
	st.paintBellFlash(gtx)
	st.drawThemeMenu(gtx)
	st.drawSearchOverlay(gtx)
	st.paintBroadcastBorder(gtx)
}

// Visual bell timing. The flash is a short, translucent full-window overlay
// that fades out; it is the muted alternative to the audible bell.
const (
	bellFlashDuration = 140 * time.Millisecond
	bellFlashAlpha    = 0x60
)

// flashBell starts a visual-bell flash at now.
func (st *clientState) flashBell(now time.Time) {
	st.bellFlashStart = now
	st.invalidate()
}

// bellFlashOpacity returns the overlay alpha for a flash that started at start.
func bellFlashOpacity(now, start time.Time) uint8 {
	if start.IsZero() {
		return 0
	}
	elapsed := now.Sub(start)
	if elapsed < 0 {
		// The event that started the flash can be timestamped a hair after the
		// frame's clock; treat that as the first frame, not as expired.
		elapsed = 0
	}
	if elapsed >= bellFlashDuration {
		return 0
	}
	frac := 1 - float64(elapsed)/float64(bellFlashDuration)
	return uint8(float64(bellFlashAlpha) * frac)
}

// paintBellFlash draws the fading overlay and keeps frames coming until it
// ends.
func (st *clientState) paintBellFlash(gtx layout.Context) {
	alpha := bellFlashOpacity(gtx.Now, st.bellFlashStart)
	if alpha == 0 {
		if !st.bellFlashStart.IsZero() {
			st.bellFlashStart = time.Time{}
		}
		return
	}
	paint.Fill(gtx.Ops, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: alpha})
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(16 * time.Millisecond)})
}

// broadcastBorderRects returns the four strips of a width-pixel frame around
// size. A width at least half the smaller dimension fills the window.
func broadcastBorderRects(size image.Point, width int) [4]image.Rectangle {
	if width <= 0 || size.X <= 0 || size.Y <= 0 {
		return [4]image.Rectangle{}
	}
	w := min(width, max(1, min(size.X, size.Y)/2))
	return [4]image.Rectangle{
		image.Rect(0, 0, size.X, w),
		image.Rect(0, size.Y-w, size.X, size.Y),
		image.Rect(0, 0, w, size.Y),
		image.Rect(size.X-w, 0, size.X, size.Y),
	}
}

// paintBroadcastBorder frames the window while broadcast input is enabled so
// the mode is visible when switching windows. It is drawn over the window
// edge and never changes pane geometry.
func (st *clientState) paintBroadcastBorder(gtx layout.Context) {
	if !st.broadcastInput || st.opts.BroadcastBorderWidth <= 0 {
		return
	}
	size := gtx.Constraints.Max
	w := gtx.Dp(st.opts.BroadcastBorderWidth)
	if w <= 0 || size.X <= 0 || size.Y <= 0 {
		return
	}
	c := broadcastBorderColor(st.opts.BroadcastBorderColor)
	for _, r := range broadcastBorderRects(size, w) {
		stack := clip.Rect(r).Push(gtx.Ops)
		paint.Fill(gtx.Ops, c)
		stack.Pop()
	}
}

// broadcastBorderColor resolves the configured frame color, falling back to
// opaque red when the spec is empty or unparsable.
func broadcastBorderColor(spec vt.Color) color.NRGBA {
	if r, g, b, ok := rgbOf(spec); ok {
		return color.NRGBA{R: r, G: g, B: b, A: 0xff}
	}
	return color.NRGBA{R: 0xff, G: 0x00, B: 0x00, A: 0xff}
}

// syncFrame decides how one frame interacts with synchronized output. hold
// keeps the last presented image and buffers damage; force repaints the whole
// pane, either because a batch closed or because the safety timeout expired.
// next is the batch start time for the following frame.
func syncFrame(now, since time.Time, sync bool) (hold, force bool, next time.Time) {
	if sync {
		if since.IsZero() {
			return true, false, now
		}
		if now.Sub(since) < syncSafety {
			return true, false, since
		}
		return false, true, now
	}
	if !since.IsZero() {
		return false, true, time.Time{}
	}
	return false, false, time.Time{}
}

// paintPaneImage paints the renderer's current image at the pane rectangle.
func paintPaneImage(gtx layout.Context, p *paneState) {
	off := op.Offset(p.rect.Min).Push(gtx.Ops)
	paint.NewImageOp(p.rnd.Image()).Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	off.Pop()
}

// drawPane draws one pane's renderer image at its layout rectangle.
func (st *clientState) drawPane(gtx layout.Context, p *paneState, focused bool) {
	if p.rnd == nil || p.mirror == nil || p.rect.Empty() {
		// A pane with no drawable rectangle still receives damage; fold it into
		// a full repaint so it cannot grow without bound.
		p.coalesceDamage()
		return
	}
	sync := p.mirror.Modes().SynchronizedOutput
	hold, force, next := syncFrame(gtx.Now, p.syncSince, sync)
	p.syncSince = next
	if sync {
		at := gtx.Now.Add(syncSafety)
		if !next.IsZero() {
			at = next.Add(syncSafety)
		}
		gtx.Execute(op.InvalidateCmd{At: at})
	}
	if hold {
		// Keep the last presented image; damage stays queued until the batch
		// closes or the safety timeout forces a repaint.
		paintPaneImage(gtx, p)
		return
	}
	if force {
		p.damage = vt.Damage{Full: true}
	}
	p.tickAnimations(gtx)
	if alt := p.mirror.Modes().AlternateScreen; alt != p.lastAlt {
		p.lastAlt = alt
		p.clearImages()
	}
	d := p.takeDamage()
	cur := p.mirror.Cursor()
	blinkOn := true
	if focused && cur.Blink && cur.Visible && p.scrollOffset == 0 && !p.mirror.Modes().SynchronizedOutput {
		blinkOn = blinkPhase(gtx.Now)
		gtx.Execute(op.InvalidateCmd{At: nextBlink(gtx.Now)})
	}
	var sel *selection.Range
	if !p.sel.Empty() {
		r := p.sel.Range
		sel = &r
	}
	var current *selection.Range
	if len(p.searchMatches) > 0 && p.searchIndex >= 0 && p.searchIndex < len(p.searchMatches) {
		r := p.searchMatches[p.searchIndex]
		current = &r
	}
	view := render.View{
		ScrollOffset:          p.scrollOffset,
		CursorOn:              blinkOn,
		CursorHollow:          !focused,
		Selection:             sel,
		SelectionColor:        st.selectionColor,
		Search:                p.searchMatches,
		SearchCurrent:         current,
		Images:                p.renderImages(p.mirror),
		VirtualImages:         p.renderVirtualImages(),
		TransparentBackground: st.opts.Background != nil,
	}
	p.rnd.Draw(p.mirror, d, view)
	paintPaneImage(gtx, p)
}

func blinkPhase(now time.Time) bool {
	return (now.UnixNano()/int64(blinkHalf))%2 == 0
}

func nextBlink(now time.Time) time.Time {
	n := now.UnixNano()/int64(blinkHalf) + 1
	return time.Unix(0, n*int64(blinkHalf))
}

// --- tab bar ---------------------------------------------------------------

type tabBarCache struct {
	img         *image.RGBA
	width       int
	height      int
	active      int
	scroll      int
	fontPx      int
	bg          color.NRGBA
	fg          color.NRGBA
	activeBG    color.NRGBA
	accent      color.NRGBA
	delimiter   color.NRGBA
	delimiterPx int
	labels      []string
	tabW        int
	valid       bool
}

// tabFaceCache keeps the parsed tab-label font alive alongside its face.
type tabFaceCache struct {
	face font.Face
	font *opentype.Font
	px   int
}

func (st *clientState) closeTabFace() {
	if st.tabFace.face != nil {
		_ = st.tabFace.face.Close()
	}
	st.tabFace = tabFaceCache{}
	if st.previewFace.face != nil {
		_ = st.previewFace.face.Close()
	}
	st.previewFace = tabFaceCache{}
}

// ensureTabFace parses the configured tab-bar font at px device pixels. A nil
// face means tabs render without labels but the strip chrome still draws.
func (st *clientState) ensureTabFace(px int) font.Face {
	return st.ensureUIFace(&st.tabFace, px)
}

// ensurePreviewFace parses the same family at a smaller size for picker
// previews. It uses its own cache so alternating with the tab face does not
// rebuild both every frame.
func (st *clientState) ensurePreviewFace(px int) font.Face {
	return st.ensureUIFace(&st.previewFace, px)
}

func (st *clientState) ensureUIFace(cache *tabFaceCache, px int) font.Face {
	if cache.face != nil && cache.px == px {
		return cache.face
	}
	if cache.face != nil {
		_ = cache.face.Close()
	}
	*cache = tabFaceCache{}
	data := st.opts.TabBar.FontData
	var (
		f   *opentype.Font
		err error
	)
	if len(data) == 0 {
		f, err = opentype.Parse(gomono.TTF)
	} else {
		var coll *opentype.Collection
		coll, err = opentype.ParseCollection(data)
		if err == nil {
			idx := st.opts.TabBar.FontIndex
			if idx < 0 || idx >= coll.NumFonts() {
				err = fmt.Errorf("tab bar font index %d out of range (%d face(s))", idx, coll.NumFonts())
			} else {
				f, err = coll.Font(idx)
			}
		}
	}
	if err != nil {
		slog.Warn("clientui: UI font", "err", err)
		return nil
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{
		Size:    float64(px),
		DPI:     72,
		Hinting: font.HintingFull,
	})
	if err != nil {
		slog.Warn("clientui: UI font face", "err", err)
		return nil
	}
	*cache = tabFaceCache{face: face, font: f, px: px}
	return face
}

func (st *clientState) tabBarFontPx(gtx layout.Context) int {
	if size := st.opts.TabBar.FontSize; size > 0 {
		return max(6, gtx.Sp(size))
	}
	return max(9, int(float64(st.tabBarH)*0.55))
}

type tabStyle struct {
	bg          color.NRGBA
	fg          color.NRGBA
	activeBG    color.NRGBA
	accent      color.NRGBA
	delimiter   color.NRGBA
	delimiterPx int
	fontPx      int
}

func (st *clientState) tabStyle() tabStyle {
	bg := chromeBackground(st.opts.BackgroundColor)
	if c := st.opts.TabBar.Background; c.Mode == vt.ColorRGB {
		bg = color.NRGBA{R: c.R, G: c.G, B: c.B, A: 255}
	}
	fg := chromeForeground(st.opts.ForegroundColor)
	if c := st.opts.TabBar.Foreground; c.Mode == vt.ColorRGB {
		fg = color.NRGBA{R: c.R, G: c.G, B: c.B, A: 255}
	}
	activeBG := blend(bg, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 255}, 0.10)
	if c := st.opts.TabBar.ActiveBackground; c.Mode == vt.ColorRGB {
		activeBG = color.NRGBA{R: c.R, G: c.G, B: c.B, A: 255}
	}
	accent := color.NRGBA{R: 0x3b, G: 0x82, B: 0xf6, A: 255}
	if c := st.opts.SelectionColor; c.Mode == vt.ColorRGB {
		accent = color.NRGBA{R: c.R, G: c.G, B: c.B, A: 255}
	}
	if c := st.opts.TabBar.Accent; c.Mode == vt.ColorRGB {
		accent = color.NRGBA{R: c.R, G: c.G, B: c.B, A: 255}
	}
	delimiter := blend(fg, bg, 0.7)
	if c := st.opts.TabBar.Delimiter; c.Mode == vt.ColorRGB {
		delimiter = color.NRGBA{R: c.R, G: c.G, B: c.B, A: 255}
	}
	return tabStyle{bg: bg, fg: fg, activeBG: activeBG, accent: accent, delimiter: delimiter}
}

func tabLabels(tabs []*tabState) []string {
	labels := make([]string, len(tabs))
	for i, t := range tabs {
		label := "Terminal"
		if t.active != nil {
			if title := t.active.mirror.Title(); title != "" {
				label = title
			}
		}
		if glyph := programGlyph(t.programState()); glyph != "" {
			label = glyph + " " + label
		}
		labels[i] = label
	}
	return labels
}

// tabWidth returns the device-pixel width of one tab. "fill" gives each tab
// an equal share of the strip; "fit" (the default) caps that share at the
// height-derived width. maxPx is the configured cap in device pixels, zero for
// the mode's default.
func tabWidth(width, height, count int, mode string, maxPx int) int {
	if count <= 0 || width <= 0 {
		return 0
	}
	tabW := width / count
	capW := height * 9
	if mode == "fill" {
		capW = 0
	}
	if maxPx > 0 && (capW == 0 || maxPx < capW) {
		capW = maxPx
	}
	if capW > 0 && tabW > capW {
		tabW = capW
	}
	if tabW < 24 {
		tabW = 24
	}
	return tabW
}

func (st *clientState) tabAt(x, width int) int {
	n := len(st.tabs)
	if n == 0 || width <= 0 || x < 0 {
		return -1
	}
	tabW := st.tabW
	if tabW <= 0 {
		tabW = tabWidth(width, st.tabBarH, n, st.opts.TabBar.WidthMode, 0)
	}
	if tabW <= 0 {
		return -1
	}
	idx := (x + st.tabScroll) / tabW
	if idx >= n {
		return -1
	}
	return idx
}

// clampTabScroll keeps the strip inside its content.
func clampTabScroll(scroll, count, tabW, width int) int {
	if count <= 1 || tabW <= 0 || width <= 0 {
		return 0
	}
	maxScroll := count*tabW - width
	if maxScroll < 0 {
		maxScroll = 0
	}
	if scroll < 0 {
		return 0
	}
	if scroll > maxScroll {
		return maxScroll
	}
	return scroll
}

// revealTab returns the scroll offset that shows the active tab without
// disturbing a deliberate scroll when it is already visible.
func revealTab(scroll, active, tabW, width, count int) int {
	if count <= 1 || tabW <= 0 || width <= 0 || active < 0 {
		return 0
	}
	start := active * tabW
	if start < scroll {
		scroll = start
	} else if end := start + tabW; end > scroll+width {
		scroll = end - width
	}
	return clampTabScroll(scroll, count, tabW, width)
}

// paintTabBar composites the strip at the top of the window. This cut does not
// scroll the strip horizontally; tabs beyond the bar width are clipped.
func (st *clientState) paintTabBar(gtx layout.Context) {
	width := gtx.Constraints.Max.X
	if st.tabBarH <= 0 || width <= 0 || len(st.tabs) <= 1 {
		return
	}
	labels := tabLabels(st.tabs)
	style := st.tabStyle()
	style.fontPx = st.tabBarFontPx(gtx)
	cache := &st.tabBar
	style.delimiterPx = gtx.Dp(unit.Dp(st.opts.TabBar.DelimiterSize))
	needs := !cache.valid || cache.width != width || cache.height != st.tabBarH ||
		cache.active != st.activeTab || cache.scroll != st.tabScroll || cache.fontPx != style.fontPx ||
		cache.tabW != st.tabW ||
		cache.bg != style.bg || cache.fg != style.fg ||
		cache.activeBG != style.activeBG || cache.accent != style.accent ||
		cache.delimiter != style.delimiter || cache.delimiterPx != style.delimiterPx ||
		!slices.Equal(cache.labels, labels)
	if needs {
		face := st.ensureTabFace(style.fontPx)
		cache.img = renderTabBar(width, st.tabBarH, st.tabW, labels, st.activeTab, st.tabScroll, face, style)
		cache.width, cache.height = width, st.tabBarH
		cache.active, cache.scroll, cache.fontPx = st.activeTab, st.tabScroll, style.fontPx
		cache.bg, cache.fg = style.bg, style.fg
		cache.activeBG, cache.accent = style.activeBG, style.accent
		cache.delimiter, cache.delimiterPx = style.delimiter, style.delimiterPx
		cache.labels = slices.Clone(labels)
		cache.tabW = st.tabW
		cache.valid = true
	}
	paint.NewImageOp(cache.img).Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

// renderTabBar draws a simple strip: one equal-width cell per tab, an accent
// bar under the active tab, vertical borders between tabs and a left-aligned
// label.
func renderTabBar(width, height, tabW int, labels []string, active, scroll int, face font.Face, style tabStyle) *image.RGBA {
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	inactive := blend(style.bg, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 255}, 0.035)
	draw.Draw(img, img.Bounds(), image.NewUniform(inactive), image.Point{}, draw.Src)
	if len(labels) == 0 {
		return img
	}
	if tabW <= 0 {
		return img
	}
	delimW := 0
	if style.delimiterPx > 0 {
		delimW = min(style.delimiterPx, max(1, tabW/2))
	}
	pad := max(6, height/4)
	if delimW > 0 {
		pad = max(pad, delimW/2+2)
	}
	bounds := img.Bounds()
	paintRect := func(r image.Rectangle, c color.NRGBA) {
		if r = r.Intersect(bounds); !r.Empty() {
			draw.Draw(img, r, image.NewUniform(c), image.Point{}, draw.Src)
		}
	}
	for i := range labels {
		x := i*tabW - scroll
		if x >= width {
			break
		}
		end := min(x+tabW, width)
		if end <= 0 {
			continue
		}
		if i == active {
			paintRect(image.Rect(x, 0, end, height), style.activeBG)
			bar := max(2, height/13)
			paintRect(image.Rect(x, height-bar, end, height), style.accent)
		}
	}
	// One border at every tab edge. Centering it on the boundary gives each
	// tab a visible left and right edge without doubling the shared line.
	if delimW > 0 {
		for i := 0; i <= len(labels); i++ {
			x := i*tabW - scroll
			if x-delimW/2 >= width {
				break
			}
			left := x - delimW/2
			if i == 0 {
				left = x
			} else if i == len(labels) {
				left = x - delimW
			}
			paintRect(image.Rect(left, 0, left+delimW, height), style.delimiter)
		}
	}
	if face == nil {
		return img
	}
	for i, label := range labels {
		x := i*tabW - scroll
		if x >= width {
			break
		}
		end := min(x+tabW, width)
		if end <= 0 {
			continue
		}
		labelColor := style.fg
		if i != active {
			labelColor = blend(style.fg, style.bg, 0.35)
		}
		drawer := font.Drawer{Dst: img, Src: image.NewUniform(labelColor), Face: face}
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

func pointerCursor(name string) pointer.Cursor {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "none":
		return pointer.CursorNone
	case "text", "ibeam", "xterm":
		return pointer.CursorText
	case "vertical-text":
		return pointer.CursorVerticalText
	case "pointer", "hand", "hand1", "hand2", "help":
		return pointer.CursorPointer
	case "crosshair", "cross", "cell":
		return pointer.CursorCrosshair
	case "move", "all-scroll", "fleur":
		return pointer.CursorAllScroll
	case "col-resize", "col", "ew-resize":
		return pointer.CursorEastWestResize
	case "row-resize", "row", "ns-resize":
		return pointer.CursorNorthSouthResize
	case "e-resize":
		return pointer.CursorEastResize
	case "w-resize":
		return pointer.CursorWestResize
	case "n-resize":
		return pointer.CursorNorthResize
	case "s-resize":
		return pointer.CursorSouthResize
	case "ne-resize":
		return pointer.CursorNorthEastResize
	case "nw-resize":
		return pointer.CursorNorthWestResize
	case "se-resize":
		return pointer.CursorSouthEastResize
	case "sw-resize":
		return pointer.CursorSouthWestResize
	case "nesw-resize":
		return pointer.CursorNorthEastSouthWestResize
	case "nwse-resize":
		return pointer.CursorNorthWestSouthEastResize
	case "grab":
		return pointer.CursorGrab
	case "grabbing":
		return pointer.CursorGrabbing
	case "not-allowed", "no-drop":
		return pointer.CursorNotAllowed
	case "wait", "watch":
		return pointer.CursorWait
	case "progress":
		return pointer.CursorProgress
	default:
		return pointer.CursorDefault
	}
}
