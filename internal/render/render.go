// Package render draws a vt.Screen into an RGBA image.
//
// M2 uses a software renderer with a per-glyph mask cache. The image is handed
// to the window backend (Gio) as a single texture, so this package has no UI
// dependency and can be tested headlessly.
package render

import (
	"container/list"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"

	"github.com/kiltum/term/internal/selection"
	"github.com/kiltum/term/vt"
)

const (
	maxGlyphs = 4096
	// maxColorGlyphs bounds the rasterized emoji cache. Each entry is one
	// cell-sized RGBA image; clearing the map releases all of them.
	maxColorGlyphs = 256
	// maxUniforms bounds the solid-color cache. Truecolor output can produce an
	// unbounded number of distinct colors; when the cap is reached the cache is
	// dropped rather than growing without limit.
	maxUniforms = 4096
	// maxScaledImages and maxScaledImageBytes bound the scaled-inline-image
	// cache. Entries are evicted least-recently-used first, and an entry that
	// is no longer in the view is dropped immediately.
	maxScaledImages     = 64
	maxScaledImageBytes = 64 << 20
)

// maxCellHeight bounds the cell height a line-height multiplier may produce.
// A taller cell buys nothing but oversized glyph masks, and the limit turns a
// mistyped multiplier into a clear startup error instead of an allocation
// failure.
const maxCellHeight = 4096

// selectionAccent is blended over a selected cell's background. A single fixed
// translucent blue stays readable with both light and dark themes; the UI can
// override it with View.SelectionColor.
var selectionAccent = color.NRGBA{R: 0x3b, G: 0x82, B: 0xf6, A: 255}

// Search highlights are fixed translucent ambers: ordinary matches are dimmer,
// the focused match is stronger and more orange so it stands out.
var (
	searchAccent        = color.NRGBA{R: 0xff, G: 0xc1, B: 0x07, A: 255}
	searchCurrentAccent = color.NRGBA{R: 0xff, G: 0x8c, B: 0x00, A: 255}
)

const (
	selectionAlpha     = 96
	searchAlpha        = 110
	searchCurrentAlpha = 160
	maxDocumentCol     = 1 << 30
)

var (
	fontOnce sync.Once
	fontData *opentype.Font
	fontErr  error
)

func loadFont() (*opentype.Font, error) {
	fontOnce.Do(func() {
		fontData, fontErr = opentype.Parse(gomono.TTF)
	})
	return fontData, fontErr
}

type glyphKey struct {
	text  string
	r     rune
	cells int
}

// colorJob is one pending emoji rasterization handed to the worker.
type colorJob struct {
	key           glyphKey
	text          string
	width, height int
}

// ScreenSource is the read-only screen state Draw needs. Both a live
// *vt.Screen and a *vt.RenderSnapshot satisfy it; the snapshot lets the UI
// release the session lock before drawing.
type ScreenSource interface {
	Size() (cols, rows int)
	ScrollbackLen() int
	Cursor() vt.Cursor
	DefaultColors() (fg, bg, cursor vt.Color)
	ReverseVideo() bool
	PaletteColor(i uint8) vt.Color
	ScrollbackRow(i int) []vt.Cell
	Row(y int) []vt.Cell
	CellText(c vt.Cell) string
}

// View selects what to draw.
type View struct {
	// ScrollOffset is the number of lines scrolled up from the live screen.
	ScrollOffset int
	// CursorOn controls cursor blinking. It only applies at offset zero.
	CursorOn bool
	// CursorHollow draws the cursor as an outline around the whole cell instead
	// of the configured style. The UI uses it for panes and windows that do not
	// have keyboard focus, so focus remains visible when blinking is off.
	CursorHollow bool
	// Selection is an optional highlight in absolute document coordinates:
	// row 0 is the oldest scrollback line, so it is independent of
	// ScrollOffset. Pass nil for no selection. The range is expected to be
	// mode-expanded by internal/selection.
	Selection *selection.Range
	// Search lists every search match in the same absolute document
	// coordinates as Selection. Each match gets a translucent amber highlight.
	Search []selection.Range
	// SearchCurrent is the focused search match. It is drawn stronger and more
	// orange than Search and wins when a cell belongs to both. Pass nil when no
	// match is focused.
	SearchCurrent *selection.Range
	// SelectionColor overrides the selection accent. A zero alpha keeps the
	// built-in accent; a non-zero alpha selects this color while retaining the
	// fixed translucent blend.
	SelectionColor color.NRGBA
	// Images are inline image placements. Row is in absolute document
	// coordinates (row 0 is the oldest retained scrollback line). Images are
	// drawn over cell contents, below the cursor.
	Images []Image
	// VirtualImages are kitty Unicode-placeholder sources. Cells with a
	// non-zero Cell.Image reference one of these and draw the matching slice.
	VirtualImages []VirtualImage
}

// VirtualImage is one kitty U=1 placement source. Cols and Rows are the cell
// rectangle the image was created for.
type VirtualImage struct {
	ID          uint32
	PlacementID uint32
	Src         image.Image
	Cols, Rows  int
}

// Image is one inline image placement in document coordinates.
type Image struct {
	// ID is unique for the lifetime of the placement; it keys the scaled-image
	// cache. Zero disables caching.
	ID uint32
	// Generation distinguishes animation frames that share an ID. Zero is the
	// static first generation.
	Generation uint32
	// PlacementID separates multiple placements of one image in the cache.
	PlacementID uint32
	// Virtual marks a Unicode-placeholder source, keeping its cache entry
	// distinct from a normal placement of the same image.
	Virtual bool
	// Row is the absolute document row of the image's top edge.
	Row int
	// Col is the starting cell column.
	Col int
	// Cols and Rows are the cell span, used when Width or Height is zero.
	Cols, Rows int
	// Width and Height are the display size in pixels.
	Width, Height int
	// X and Y are pixel offsets inside the starting cell.
	X, Y int
	// Src is the decoded source image.
	Src image.Image
	// Z orders overlapping placements; lower values draw first.
	Z int
}

type scaledImageKey struct {
	id          uint32
	generation  uint32
	placementID uint32
	virtual     bool
	width       int
	height      int
}

// scaledImageEntry is one LRU cache node. img is the scaled RGBA copy and size
// is its byte cost (len(Pix)).
type scaledImageEntry struct {
	key  scaledImageKey
	img  *image.RGBA
	size int
}

// Renderer owns a software frame buffer and a glyph cache.
type Renderer struct {
	fontPx int
	// font is the parsed font backing face. The sfnt font keeps the caller's
	// font data alive and immutable for as long as the face is used.
	font *opentype.Font
	face font.Face
	// ascent is the baseline offset inside a cell. It includes the vertical
	// centering shift added by Options.LineHeight.
	ascent int
	cellW  int
	cellH  int

	img         *image.RGBA
	needFull    bool
	fullRows    []int
	lastCursorY int

	// lastSelection tracks the previously drawn highlight so a selection
	// change can repaint the affected rows without a full frame.
	lastSelection      selection.Range
	hasSelection       bool
	lastSelectionColor color.NRGBA

	// lastSearch tracks the previously drawn search state and the visible
	// document row window it was mapped through, so a highlight or scroll
	// change repaints the rows it left and entered.
	lastSearch      []selection.Range
	lastCurrent     selection.Range
	hasCurrent      bool
	lastSearchFirst int
	lastSearchLast  int
	lastSearchRows  int
	// searchHits and currentHits are the per-row buckets for the current
	// search state, rebuilt only when that state or the viewport changes.
	searchHits  map[int][]selection.Range
	currentHits map[int][]selection.Range

	glyphs     map[glyphKey]*image.Alpha
	glyphLRU   *list.List
	glyphElems map[glyphKey]*list.Element
	uniforms   map[color.NRGBA]*image.Uniform
	// fallbackFaces/fallbackFonts are the ordered fallback chain. runeFace
	// caches which face (nil = primary) serves each first rune.
	fallbackFaces []font.Face
	fallbackFonts []*opentype.Font
	runeFace      map[rune]font.Face
	colorGlyph    func(text string, width, height int) (image.Image, bool)
	invalidate    func()
	colorMu       sync.Mutex
	colorGlyphs   map[glyphKey]*image.RGBA
	colorMiss     map[glyphKey]struct{}
	colorPending  map[glyphKey]bool
	colorCh       chan colorJob
	colorStop     chan struct{}
	colorStopOnce sync.Once
	colorReady    atomic.Bool
	// imageOrder is a scratch slice for z-ordering placements without a
	// per-frame allocation; imagePresent is the matching scratch set.
	imageOrder   []Image
	imagePresent map[uint32]struct{}
	// imageCache is an LRU of scaled placements: imageCache maps a key to its
	// list element, imageLRU holds the elements most-recently-used first, and
	// imageBytes/imageLimit budget it.
	imageCache map[scaledImageKey]*list.Element
	imageLRU   *list.List
	imageBytes int
	imageLimit int
	// lig is non-nil when shaped runs are enabled.
	lig *ligatureState
}

// FallbackFont is one parsed fallback font file. Index selects a face inside a
// collection and is zero for a single-face font.
type FallbackFont struct {
	Data  []byte
	Index int
}

// Options selects the font and cell metrics for a Renderer.
type Options struct {
	// FontPx is the font size in device pixels. Values below 6 clamp to 6.
	FontPx int
	// FontData is TTF/OTF/TTC/OTC data. A nil or empty slice uses the embedded
	// Go Mono font, which is also what New selects. The data must stay
	// unchanged for the life of the renderer.
	FontData []byte
	// FontIndex selects a face inside a font collection. It must be in range
	// for the supplied data and is zero for a single-face font or the
	// embedded font.
	FontIndex int
	// FallbackFonts are tried in order when the primary face has no glyph for
	// a cell's first rune. They are parsed at FontPx and owned by the
	// renderer for its lifetime.
	FallbackFonts []FallbackFont
	// ColorGlyph renders an emoji cluster into a width x height premultiplied
	// RGBA image. Nil disables color emoji. The returned image may be scaled.
	ColorGlyph func(text string, width, height int) (image.Image, bool)
	// Invalidate schedules another frame. When set, color glyphs are
	// rasterised on a worker goroutine so a slow system emoji font cannot
	// stall the event loop; Draw uses a monochrome placeholder until the
	// image arrives. Nil makes color glyph rendering synchronous.
	Invalidate func()
	// LineHeight scales the font's natural line height. Values <= 0 and 1 use
	// the font metrics unchanged. Any other value rounds the cell height to
	// the nearest pixel, clamps it to at least FontPx (so a tight multiplier
	// may clip descenders) and centers the glyph vertically in the resulting
	// cell. The cell may not exceed 4096 pixels.
	LineHeight float64
	// Ligatures enables font shaping for printable ASCII runs so GSUB/GPOS
	// substitutions (Fira Code, JetBrains Mono) draw as the font intends.
	// Off by default; text outside ASCII, fallback glyphs, emoji and grapheme
	// clusters keep the existing per-cell path.
	Ligatures bool
}

// New creates a renderer using the embedded Go Mono font at fontPx device
// pixels with the font's natural line height.
func New(fontPx int) (*Renderer, error) {
	return NewWithOptions(Options{FontPx: fontPx})
}

// NewWithOptions creates a renderer from opts. It is New with a selectable
// font and line height; with a zero Options it behaves exactly like New.
func NewWithOptions(opts Options) (*Renderer, error) {
	fontPx := opts.FontPx
	if fontPx < 6 {
		fontPx = 6
	}

	var f *opentype.Font
	if len(opts.FontData) == 0 {
		if opts.FontIndex != 0 {
			return nil, fmt.Errorf("render: font index %d out of range for the embedded font", opts.FontIndex)
		}
		var err error
		f, err = loadFont()
		if err != nil {
			return nil, err
		}
	} else {
		var err error
		f, err = parseFont(opts.FontData, opts.FontIndex)
		if err != nil {
			return nil, err
		}
	}

	face, err := opentype.NewFace(f, &opentype.FaceOptions{
		Size:    float64(fontPx),
		DPI:     72,
		Hinting: font.HintingFull,
	})
	if err != nil {
		return nil, err
	}

	m := face.Metrics()
	cellH := m.Height.Ceil()
	if cellH < fontPx {
		cellH = fontPx
	}
	baseH := cellH
	if lh := opts.LineHeight; lh > 0 && lh != 1 {
		scaled := float64(baseH) * lh
		if math.IsInf(scaled, 0) || scaled > maxCellHeight {
			_ = face.Close()
			return nil, fmt.Errorf("render: line height %v yields a cell taller than %d px", opts.LineHeight, maxCellHeight)
		}
		cellH = int(math.Round(scaled))
		if cellH < fontPx {
			cellH = fontPx
		}
	}
	// Center the glyph in the (possibly taller or shorter) cell by shifting the
	// baseline. At the natural line height the shift is zero.
	ascent := m.Ascent.Ceil() + (cellH-baseH)/2

	adv, ok := face.GlyphAdvance('M')
	if !ok {
		adv, _ = face.GlyphAdvance('0')
	}
	cellW := adv.Ceil()
	if cellW < 1 {
		cellW = fontPx / 2
	}
	if cellW < 1 {
		cellW = 1
	}

	var lig *ligatureState
	if opts.Ligatures {
		data := opts.FontData
		index := opts.FontIndex
		if len(data) == 0 {
			data = gomono.TTF
			index = 0
		}
		shapeFace, sfntFont, err := parseLigatureFont(data, index)
		if err != nil {
			_ = face.Close()
			return nil, err
		}
		lig = &ligatureState{
			face:    shapeFace,
			sfnt:    sfntFont,
			shaped:  make(map[string]shapedRun, 64),
			masks:   make(map[string]*image.Alpha, 32),
			covered: make(map[rune]bool, 128),
		}
	}

	fallbackFaces, fallbackFonts, err := parseFallbackFonts(opts.FallbackFonts, fontPx)
	if err != nil {
		_ = face.Close()
		return nil, err
	}

	r := &Renderer{
		fontPx:        fontPx,
		font:          f,
		face:          face,
		fallbackFaces: fallbackFaces,
		fallbackFonts: fallbackFonts,
		runeFace:      make(map[rune]font.Face),
		colorGlyph:    opts.ColorGlyph,
		invalidate:    opts.Invalidate,
		colorGlyphs:   make(map[glyphKey]*image.RGBA),
		colorMiss:     make(map[glyphKey]struct{}),
		colorPending:  make(map[glyphKey]bool),
		ascent:        ascent,
		cellW:         cellW,
		cellH:         cellH,
		lastCursorY:   -1,
		glyphs:        make(map[glyphKey]*image.Alpha),
		glyphLRU:      list.New(),
		glyphElems:    make(map[glyphKey]*list.Element),
		uniforms:      make(map[color.NRGBA]*image.Uniform),
		imageCache:    make(map[scaledImageKey]*list.Element),
		imageLRU:      list.New(),
		imageLimit:    maxScaledImageBytes,
		lig:           lig,
	}
	if r.colorGlyph != nil && r.invalidate != nil {
		r.colorCh = make(chan colorJob, 64)
		r.colorStop = make(chan struct{})
		go r.colorWorker()
	}
	return r, nil
}

// parseFallbackFonts parses the fallback chain at fontPx. It closes any faces
// it already created if a later font is malformed.
func parseFallbackFonts(fonts []FallbackFont, fontPx int) ([]font.Face, []*opentype.Font, error) {
	faces := make([]font.Face, 0, len(fonts))
	parsed := make([]*opentype.Font, 0, len(fonts))
	closeAll := func() {
		for _, face := range faces {
			_ = face.Close()
		}
	}
	for i, fb := range fonts {
		if len(fb.Data) == 0 {
			continue
		}
		coll, err := opentype.ParseCollection(fb.Data)
		if err != nil {
			closeAll()
			return nil, nil, fmt.Errorf("render: fallback font %d: %w", i, err)
		}
		if fb.Index < 0 || fb.Index >= coll.NumFonts() {
			closeAll()
			return nil, nil, fmt.Errorf("render: fallback font %d: index %d out of range (%d faces)",
				i, fb.Index, coll.NumFonts())
		}
		f, err := coll.Font(fb.Index)
		if err != nil {
			closeAll()
			return nil, nil, fmt.Errorf("render: fallback font %d: %w", i, err)
		}
		face, err := opentype.NewFace(f, &opentype.FaceOptions{
			Size:    float64(fontPx),
			DPI:     72,
			Hinting: font.HintingFull,
		})
		if err != nil {
			closeAll()
			return nil, nil, fmt.Errorf("render: fallback font %d: %w", i, err)
		}
		faces = append(faces, face)
		parsed = append(parsed, f)
	}
	return faces, parsed, nil
}

// parseFont parses a font file and selects one face. ParseCollection also
// accepts a plain TTF/OTF, so it handles both single fonts and collections
// without relying on the file extension.
func parseFont(data []byte, index int) (*opentype.Font, error) {
	if index < 0 {
		return nil, fmt.Errorf("render: font index %d is negative", index)
	}
	coll, err := opentype.ParseCollection(data)
	if err != nil {
		return nil, fmt.Errorf("render: parse font data: %w", err)
	}
	if index >= coll.NumFonts() {
		return nil, fmt.Errorf("render: font index %d out of range (%d face(s))", index, coll.NumFonts())
	}
	f, err := coll.Font(index)
	if err != nil {
		return nil, fmt.Errorf("render: load font face %d: %w", index, err)
	}
	return f, nil
}

// Close releases the font face and drops the parsed font and caches. The
// renderer must not be drawn after Close.
func (r *Renderer) Close() error {
	var err error
	if r.face != nil {
		err = r.face.Close()
		r.face = nil
	}
	for _, face := range r.fallbackFaces {
		_ = face.Close()
	}
	r.fallbackFaces = nil
	r.fallbackFonts = nil
	if r.colorStop != nil {
		r.colorStopOnce.Do(func() { close(r.colorStop) })
	}
	r.colorMu.Lock()
	clear(r.colorGlyphs)
	clear(r.colorMiss)
	clear(r.colorPending)
	r.colorMu.Unlock()
	r.font = nil
	r.lig = nil
	clear(r.glyphs)
	clear(r.glyphElems)
	if r.glyphLRU != nil {
		r.glyphLRU.Init()
	}
	clear(r.uniforms)
	clear(r.imageCache)
	if r.imageLRU != nil {
		r.imageLRU.Init()
	}
	r.imageBytes = 0
	return err
}

// FontSize returns the font size in device pixels.
func (r *Renderer) FontSize() int { return r.fontPx }

// CellSize returns the cell dimensions in device pixels.
func (r *Renderer) CellSize() (w, h int) { return r.cellW, r.cellH }

// ViewportRows returns the number of image rows the current frame buffer
// covers. It is what a snapshot must copy to draw the whole window.
func (r *Renderer) ViewportRows() int {
	if r.img == nil || r.cellH <= 0 {
		return 0
	}
	return (r.img.Bounds().Dy() + r.cellH - 1) / r.cellH
}

// Resize allocates the frame buffer for the given window size in pixels.
func (r *Renderer) Resize(width, height int) {
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}
	if r.img == nil || r.img.Bounds().Dx() != width || r.img.Bounds().Dy() != height {
		r.img = image.NewRGBA(image.Rect(0, 0, width, height))
		r.needFull = true
	}
}

// Image returns the frame buffer to present.
func (r *Renderer) Image() *image.RGBA { return r.img }

// Draw repaints the damaged rows and the cursor. The source may be a live
// *vt.Screen (the caller holds its lock) or a *vt.RenderSnapshot (drawn
// without the lock).
func (r *Renderer) Draw(s ScreenSource, d vt.Damage, view View) {
	if r.img == nil {
		return
	}
	// Release scaled copies of placements that are no longer in the view before
	// drawing the current set.
	r.pruneScaledImages(view.Images)
	if r.colorReady.Swap(false) {
		// An emoji finished rasterising since the last frame; repaint every
		// row so the placeholder is replaced.
		r.needFull = true
	}
	if r.needFull {
		d.Full = true
		r.needFull = false
	}

	cols, screenRows := s.Size()
	scrollback := s.ScrollbackLen()
	offset := view.ScrollOffset
	if offset < 0 {
		offset = 0
	}
	if offset > scrollback {
		offset = scrollback
	}
	cur := s.Cursor()
	cursorDrawn := view.CursorOn && cur.Visible && offset == 0

	fgDef, bgDef, cursorDef := s.DefaultColors()
	// DECSCNM (reverse video) swaps the default foreground and background
	// and, like xterm, also swaps each cell's colors (an SGR 7 cell in
	// reverse-video mode cancels out).
	reverse := s.ReverseVideo()
	bgDefault := resolve(s, bgDef, bgDef)
	if reverse {
		bgDefault = resolve(s, fgDef, fgDef)
	}

	bounds := r.img.Bounds()
	imgRows := (bounds.Dy() + r.cellH - 1) / r.cellH

	rows := d.Rows
	if d.Full {
		if cap(r.fullRows) < imgRows {
			r.fullRows = make([]int, imgRows)
		}
		r.fullRows = r.fullRows[:imgRows]
		for i := range r.fullRows {
			r.fullRows[i] = i
		}
		rows = r.fullRows
	} else {
		if cursorDrawn {
			rows = appendRow(rows, cur.Y)
		}
		if r.lastCursorY >= 0 && (!cursorDrawn || r.lastCursorY != cur.Y) {
			rows = appendRow(rows, r.lastCursorY)
		}
	}

	// first is the document row shown at viewport row 0; last is the document
	// row at the last image row. Highlight ranges use document coordinates, so
	// they must be mapped through this window every frame.
	first := scrollback - offset
	last := first + imgRows - 1

	// A selection change repaints the rows it left and entered. Scrolling and
	// output still arrive as normal screen damage; the scroll offset mapping is
	// only used to find the visible rows for the current frame.
	sel := selection.Range{}
	hasSel := view.Selection != nil
	if hasSel {
		sel = *view.Selection
	}
	selAccent := selectionAccent
	if view.SelectionColor.A != 0 {
		selAccent = view.SelectionColor
	}
	if hasSel != r.hasSelection || (hasSel && sel != r.lastSelection) || selAccent != r.lastSelectionColor {
		if !d.Full {
			rows = addVisibleRangeRows(rows, r.lastSelection, r.hasSelection, first, last, imgRows)
			rows = addVisibleRangeRows(rows, sel, hasSel, first, last, imgRows)
		}
		r.lastSelection = sel
		r.hasSelection = hasSel
		r.lastSelectionColor = selAccent
	}

	// Search highlights get the same treatment, including a scroll or viewport
	// change that moves visible matches to different image rows.
	hasCurrent := view.SearchCurrent != nil
	current := selection.Range{}
	if hasCurrent {
		current = *view.SearchCurrent
	}
	if !rangesEqual(view.Search, r.lastSearch) ||
		hasCurrent != r.hasCurrent || (hasCurrent && current != r.lastCurrent) ||
		first != r.lastSearchFirst || last != r.lastSearchLast || imgRows != r.lastSearchRows {
		if !d.Full {
			rows = addSearchRows(rows, r.lastSearch, r.lastCurrent, r.hasCurrent, r.lastSearchFirst, r.lastSearchLast, imgRows)
			rows = addSearchRows(rows, view.Search, current, hasCurrent, first, last, imgRows)
		}
		r.lastSearch = append(r.lastSearch[:0], view.Search...)
		r.lastCurrent = current
		r.hasCurrent = hasCurrent
		r.lastSearchFirst = first
		r.lastSearchLast = last
		r.lastSearchRows = imgRows
		r.searchHits = indexRanges(view.Search, first, last)
		if hasCurrent {
			r.currentHits = indexRanges([]selection.Range{current}, first, last)
		} else {
			r.currentHits = nil
		}
	}
	searchHits, currentHits := r.searchHits, r.currentHits

	var virtualExact map[VirtualKey]*VirtualImage
	var virtualAny map[uint32]*VirtualImage
	if len(view.VirtualImages) > 0 {
		virtualExact = make(map[VirtualKey]*VirtualImage, len(view.VirtualImages))
		virtualAny = make(map[uint32]*VirtualImage, len(view.VirtualImages))
		for i := range view.VirtualImages {
			v := &view.VirtualImages[i]
			if v.Src == nil || v.Cols < 1 || v.Rows < 1 {
				continue
			}
			virtualExact[VirtualKey{ID: v.ID, PlacementID: v.PlacementID}] = v
			if _, ok := virtualAny[v.ID]; !ok {
				virtualAny[v.ID] = v
			}
		}
	}

	for _, y := range rows {
		if y < 0 || y >= imgRows {
			continue
		}
		y0 := y * r.cellH
		fillRect(r.img, image.Rect(0, y0, bounds.Dx(), y0+r.cellH), bgDefault)
		if y >= screenRows {
			continue
		}

		index := scrollback - offset + y
		var cells []vt.Cell
		switch {
		case index < scrollback && index >= 0:
			cells = s.ScrollbackRow(index)
		default:
			screenRow := index - scrollback
			if screenRow >= 0 && screenRow < screenRows {
				cells = s.Row(screenRow)
			}
		}
		if cells == nil {
			continue
		}
		if r.lig != nil {
			r.buildRowLigatures(cells, cols)
		}
		var pending []pendingLigature
		var decor []ligatureDecoration
		if r.lig != nil {
			pending = r.lig.pending[:0]
			decor = r.lig.decor[:0]
		}

		for x := 0; x < cols && x < len(cells); {
			c := cells[x]
			if c.Width == 0 {
				x++
				continue
			}
			w := int(c.Width)
			if w < 1 {
				w = 1
			}
			if x+w > cols {
				w = cols - x
			}
			covered := false
			runStart := -1
			if r.lig != nil {
				if x < len(r.lig.runCells) {
					covered = r.lig.runCells[x]
				}
				if x < len(r.lig.runStart) {
					runStart = r.lig.runStart[x]
				}
			}

			fg := resolve(s, c.FG, fgDef)
			cellBG := resolve(s, c.BG, bgDef)
			if c.Attr&vt.AttrBold != 0 && c.FG.Mode == vt.ColorIndexed && c.FG.Index() < 8 {
				fg = resolve(s, vt.IndexedColor(c.FG.Index()+8), fgDef)
			}
			if (c.Attr&vt.AttrReverse != 0) != reverse {
				fg, cellBG = cellBG, fg
			}
			if hasSel && rangeContainsCell(sel, index, x, w) {
				cellBG = blendColorAlpha(cellBG, selAccent, selectionAlpha)
			}
			// The focused match wins over ordinary matches and is drawn after
			// the selection blend, so it stays visible inside a selection.
			if rangesContainCell(currentHits[index], index, x, w) {
				cellBG = blendColorAlpha(cellBG, searchCurrentAccent, searchCurrentAlpha)
			} else if rangesContainCell(searchHits[index], index, x, w) {
				cellBG = blendColorAlpha(cellBG, searchAccent, searchAlpha)
			}

			rect := image.Rect(x*r.cellW, y0, (x+w)*r.cellW, y0+r.cellH)
			fillRect(r.img, rect, cellBG)

			var text string
			var ch rune
			if c.Cluster != 0 {
				text = s.CellText(c)
			} else if c.Rune != 0 && c.Rune != ' ' {
				ch = c.Rune
			}
			if c.Attr&vt.AttrConceal != 0 {
				text = ""
				ch = 0
			}
			if text != "" || ch != 0 {
				alpha := uint8(255)
				if c.Attr&vt.AttrFaint != 0 {
					alpha = 140
				}
				bold := c.Attr&vt.AttrBold != 0
				if covered {
					if runStart >= 0 && r.lig != nil {
						run := r.lig.runs[runStart]
						pending = append(pending, pendingLigature{
							rect:  image.Rect(x*r.cellW, y0, (run.start+run.cells)*r.cellW, y0+r.cellH),
							mask:  run.mask,
							fg:    fg,
							alpha: alpha,
							bold:  bold,
						})
					}
				} else if !r.drawColorGlyph(ch, text, w, rect) {
					r.drawGlyph(ch, text, w, rect, fg, alpha, bold)
				}
			}

			if r.lig != nil && covered {
				if c.Attr&vt.AttrUnderline != 0 || c.Link != 0 ||
					c.Attr&vt.AttrStrike != 0 || c.Attr&vt.AttrOverline != 0 {
					ul := fg
					if c.UL.Mode != vt.ColorDefault {
						ul = resolve(s, c.UL, fgDef)
					}
					decor = append(decor, ligatureDecoration{
						rect:           rect,
						fg:             fg,
						underline:      c.Underline,
						underlineColor: ul,
						hasUnderline:   c.Attr&vt.AttrUnderline != 0,
						link:           c.Link != 0,
						strike:         c.Attr&vt.AttrStrike != 0,
						overline:       c.Attr&vt.AttrOverline != 0,
					})
				}
			} else {
				if c.Attr&vt.AttrUnderline != 0 {
					ul := fg
					if c.UL.Mode != vt.ColorDefault {
						ul = resolve(s, c.UL, fgDef)
					}
					drawUnderline(r.img, rect, ul, c.Underline)
				} else if c.Link != 0 {
					// OSC 8 links carry no attribute bit; underline them so display
					// text cannot visually masquerade as a plain cell.
					drawUnderline(r.img, rect, fg, vt.UnderlineSingle)
				}
				if c.Attr&vt.AttrStrike != 0 {
					ym := rect.Min.Y + r.cellH/2
					fillRect(r.img, image.Rect(rect.Min.X, ym, rect.Max.X, ym+1), fg)
				}
				if c.Attr&vt.AttrOverline != 0 {
					fillRect(r.img, image.Rect(rect.Min.X, rect.Min.Y, rect.Max.X, rect.Min.Y+1), fg)
				}
			}
			if c.Image != 0 && virtualExact != nil {
				v := virtualExact[VirtualKey{ID: c.Image, PlacementID: c.Placement}]
				if v == nil && c.Placement == 0 {
					v = virtualAny[c.Image]
				}
				if v != nil {
					r.drawVirtualCell(*v, c.ImageRow, c.ImageCol, rect)
				}
			}

			x += w
		}
		for _, pl := range pending {
			drawFG := pl.fg
			if pl.alpha < 255 {
				drawFG.A = uint8(uint16(drawFG.A) * uint16(pl.alpha) / 255)
			}
			src := r.uniform(drawFG)
			draw.DrawMask(r.img, pl.rect, src, image.Point{}, pl.mask, image.Point{}, draw.Over)
			if pl.bold {
				boldRect := image.Rect(pl.rect.Min.X+1, pl.rect.Min.Y, pl.rect.Max.X+1, pl.rect.Max.Y)
				draw.DrawMask(r.img, boldRect, src, image.Point{}, pl.mask, image.Point{}, draw.Over)
			}
		}
		for _, d := range decor {
			if d.hasUnderline {
				drawUnderline(r.img, d.rect, d.underlineColor, d.underline)
			} else if d.link {
				drawUnderline(r.img, d.rect, d.fg, vt.UnderlineSingle)
			}
			if d.strike {
				ym := d.rect.Min.Y + r.cellH/2
				fillRect(r.img, image.Rect(d.rect.Min.X, ym, d.rect.Max.X, ym+1), d.fg)
			}
			if d.overline {
				fillRect(r.img, image.Rect(d.rect.Min.X, d.rect.Min.Y, d.rect.Max.X, d.rect.Min.Y+1), d.fg)
			}
		}
		if r.lig != nil {
			r.lig.pending = pending
			r.lig.decor = decor
		}
	}

	r.drawImages(view.Images, first, bounds)
	if cursorDrawn {
		r.drawCursor(s, cursorDef, view.CursorHollow)
		r.lastCursorY = cur.Y
	} else {
		r.lastCursorY = -1
	}
}

// appendRow appends y to rows if it is not already present.
func appendRow(rows []int, y int) []int {
	for _, existing := range rows {
		if existing == y {
			return rows
		}
	}
	return append(rows, y)
}

// addSearchRows appends the visible image rows covered by ordinary matches and
// the focused match. first and last are the document rows mapped to viewport
// rows 0 and imgRows-1 in the frame those ranges were drawn.
func addSearchRows(rows []int, ranges []selection.Range, current selection.Range, hasCurrent bool, first, last, imgRows int) []int {
	for _, rng := range ranges {
		rows = addVisibleRangeRows(rows, rng, true, first, last, imgRows)
	}
	return addVisibleRangeRows(rows, current, hasCurrent, first, last, imgRows)
}

// addVisibleRangeRows appends the image rows a document range covers inside the
// window [first,last].
func addVisibleRangeRows(rows []int, rng selection.Range, set bool, first, last, imgRows int) []int {
	if !set {
		return rows
	}
	start, end := rng.Normalize()
	if start.Row > last || end.Row < first {
		return rows
	}
	if start.Row < first {
		start.Row = first
	}
	if end.Row > last {
		end.Row = last
	}
	for row := start.Row; row <= end.Row; row++ {
		y := row - first
		if y >= 0 && y < imgRows {
			rows = appendRow(rows, y)
		}
	}
	return rows
}

// indexRanges buckets ranges by document row and clips them to the visible
// window, so a cell only checks the handful of spans on its own row.
func indexRanges(ranges []selection.Range, first, last int) map[int][]selection.Range {
	if len(ranges) == 0 {
		return nil
	}
	out := make(map[int][]selection.Range, len(ranges))
	for _, rng := range ranges {
		start, end := rng.Normalize()
		lo, hi := start.Row, end.Row
		if lo < first {
			lo = first
		}
		if hi > last {
			hi = last
		}
		for row := lo; row <= hi; row++ {
			from, to := 0, maxDocumentCol
			if row == start.Row {
				from = start.Col
			}
			if row == end.Row {
				to = end.Col
			}
			if from < 0 {
				from = 0
			}
			if to < from {
				continue
			}
			out[row] = append(out[row], selection.Range{
				Anchor: selection.Point{Row: row, Col: from},
				Focus:  selection.Point{Row: row, Col: to},
			})
		}
	}
	return out
}

// rangeContainsCell reports whether a range covers the cell, including the
// continuation column of a wide glyph.
func rangeContainsCell(rng selection.Range, row, col, width int) bool {
	return rng.Contains(row, col) || (width > 1 && rng.Contains(row, col+1))
}

// rangesContainCell reports whether any range covers the cell, including the
// continuation column of a wide glyph.
func rangesContainCell(ranges []selection.Range, row, col, width int) bool {
	for _, rng := range ranges {
		if rangeContainsCell(rng, row, col, width) {
			return true
		}
	}
	return false
}

// rangesEqual compares two ordered range slices by value, so a caller that
// rebuilds an identical slice each frame does not trigger a repaint.
func rangesEqual(a, b []selection.Range) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// blendColor blends src over dst with the fixed selection alpha.
func blendColor(dst, src color.NRGBA) color.NRGBA {
	return blendColorAlpha(dst, src, selectionAlpha)
}

// blendColorAlpha blends src over dst with the given alpha.
func blendColorAlpha(dst, src color.NRGBA, alpha uint8) color.NRGBA {
	a := uint32(alpha)
	inv := 255 - a
	return color.NRGBA{
		R: uint8((uint32(src.R)*a + uint32(dst.R)*inv) / 255),
		G: uint8((uint32(src.G)*a + uint32(dst.G)*inv) / 255),
		B: uint8((uint32(src.B)*a + uint32(dst.B)*inv) / 255),
		A: 255,
	}
}

func (r *Renderer) drawGlyph(ch rune, text string, cells int, dst image.Rectangle, fg color.NRGBA, alpha uint8, bold bool) {
	key := glyphKey{text: text, r: ch, cells: cells}
	mask, ok := r.glyphs[key]
	if ok {
		if elem := r.glyphElems[key]; elem != nil {
			r.glyphLRU.MoveToFront(elem)
		}
	} else {
		face := r.face
		if probe := firstRune(ch, text); probe != 0 {
			face = r.faceFor(probe)
		}
		mask = r.rasterize(face, text, ch, cells)
		if len(r.glyphs) >= maxGlyphs {
			if back := r.glyphLRU.Back(); back != nil {
				old := back.Value.(glyphKey)
				delete(r.glyphs, old)
				delete(r.glyphElems, old)
				r.glyphLRU.Remove(back)
			}
		}
		r.glyphs[key] = mask
		r.glyphElems[key] = r.glyphLRU.PushFront(key)
	}

	if alpha < 255 {
		fg.A = uint8(uint16(fg.A) * uint16(alpha) / 255)
	}
	src := r.uniform(fg)
	rect := image.Rect(dst.Min.X, dst.Min.Y, dst.Min.X+mask.Bounds().Dx(), dst.Min.Y+r.cellH)
	draw.DrawMask(r.img, rect, src, image.Point{}, mask, image.Point{}, draw.Over)
	if bold {
		boldRect := image.Rect(rect.Min.X+1, rect.Min.Y, rect.Max.X+1, rect.Max.Y)
		draw.DrawMask(r.img, boldRect, src, image.Point{}, mask, image.Point{}, draw.Over)
	}
}

// drawColorGlyph draws an emoji cluster when the platform supplies a color
// image. It returns false for text presentation and for clusters the
// monochrome chain already covers, keeping normal text on the fast path. With
// an Invalidate callback the raster happens on a worker goroutine and this
// frame keeps the monochrome placeholder.
func (r *Renderer) drawColorGlyph(ch rune, text string, cells int, rect image.Rectangle) bool {
	if r.colorGlyph == nil {
		return false
	}
	cluster := text
	if cluster == "" {
		if ch == 0 {
			return false
		}
		cluster = string(ch)
	}
	probe := firstRune(ch, text)
	presentation := emojiPresentation(cluster)
	if !presentation && r.covered(probe) {
		return false
	}
	key := glyphKey{text: cluster, r: ch, cells: cells}

	r.colorMu.Lock()
	if img, ok := r.colorGlyphs[key]; ok {
		r.colorMu.Unlock()
		draw.Draw(r.img, rect, img, img.Bounds().Min, draw.Over)
		return true
	}
	if _, missed := r.colorMiss[key]; missed {
		r.colorMu.Unlock()
		return false
	}
	if r.colorCh != nil {
		if r.colorPending[key] {
			r.colorMu.Unlock()
			return false
		}
		r.colorPending[key] = true
		r.colorMu.Unlock()
		job := colorJob{key: key, text: cluster, width: rect.Dx(), height: rect.Dy()}
		select {
		case r.colorCh <- job:
		case <-r.colorStop:
			r.colorMu.Lock()
			delete(r.colorPending, key)
			r.colorMu.Unlock()
		default:
			// Queue full: drop the request; the next frame can retry.
			r.colorMu.Lock()
			delete(r.colorPending, key)
			r.colorMu.Unlock()
		}
		return false
	}
	r.colorMu.Unlock()

	// Synchronous path: no event loop to wake, so the frame waits.
	src, ok := r.colorGlyph(cluster, rect.Dx(), rect.Dy())
	if !ok {
		// Remember that this cluster has no color glyph so a rare missing
		// character does not call CoreText again on every frame.
		r.colorMu.Lock()
		if len(r.colorMiss) >= maxColorGlyphs {
			clear(r.colorMiss)
		}
		r.colorMiss[key] = struct{}{}
		r.colorMu.Unlock()
		return false
	}
	img := colorImage(src, rect.Dx(), rect.Dy())
	r.colorMu.Lock()
	if len(r.colorGlyphs) >= maxColorGlyphs {
		clear(r.colorGlyphs)
	}
	r.colorGlyphs[key] = img
	r.colorMu.Unlock()
	draw.Draw(r.img, rect, img, img.Bounds().Min, draw.Over)
	return true
}

// colorImage normalizes a provider result to a width x height RGBA image.
func colorImage(src image.Image, width, height int) *image.RGBA {
	if rgba, ok := src.(*image.RGBA); ok && rgba.Bounds().Dx() == width && rgba.Bounds().Dy() == height {
		return rgba
	}
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
	return dst
}

// colorWorker rasterises emoji off the frame goroutine. One worker per
// renderer keeps platform font APIs single-threaded.
func (r *Renderer) colorWorker() {
	// Keep the platform font APIs on one OS thread. CoreText's font and strike
	// caches are per-thread; hopping threads made some emoji take a second to
	// initialise again.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for {
		select {
		case job := <-r.colorCh:
			src, ok := r.colorGlyph(job.text, job.width, job.height)
			var img *image.RGBA
			if ok {
				img = colorImage(src, job.width, job.height)
			}
			r.colorMu.Lock()
			delete(r.colorPending, job.key)
			if img != nil {
				if len(r.colorGlyphs) >= maxColorGlyphs {
					clear(r.colorGlyphs)
				}
				r.colorGlyphs[job.key] = img
				r.colorReady.Store(true)
			} else {
				if len(r.colorMiss) >= maxColorGlyphs {
					clear(r.colorMiss)
				}
				r.colorMiss[job.key] = struct{}{}
			}
			r.colorMu.Unlock()
			if img != nil && r.invalidate != nil {
				r.invalidate()
			}
		case <-r.colorStop:
			return
		}
	}
}

// covered reports whether the primary or a fallback monochrome font has a
// glyph for ch.
func (r *Renderer) covered(ch rune) bool {
	if hasGlyph(r.font, ch) {
		return true
	}
	for _, f := range r.fallbackFonts {
		if hasGlyph(f, ch) {
			return true
		}
	}
	return false
}

// emojiPresentation reports whether a cluster should use the color emoji
// rasterizer. VS15 forces text presentation, VS16 forces emoji presentation,
// and otherwise the Unicode default-emoji ranges decide.
func emojiPresentation(text string) bool {
	first := rune(0)
	hasVS15, hasVS16 := false, false
	for i, r := range text {
		if i == 0 {
			first = r
		}
		switch r {
		case 0xFE0E:
			hasVS15 = true
		case 0xFE0F:
			hasVS16 = true
		}
	}
	if hasVS15 {
		return false
	}
	if hasVS16 {
		return true
	}
	return isEmojiRune(first)
}

// isEmojiRune reports the Emoji_Presentation ranges plus the astral emoji
// blocks. Text-presentation symbols such as heart or star need VS16 to become
// color emoji, which the caller checks separately.
func isEmojiRune(r rune) bool {
	if r >= 0x1F000 && r <= 0x1FAFF {
		return true
	}
	switch {
	case r == 0x231A || r == 0x231B,
		r >= 0x23E9 && r <= 0x23EC,
		r == 0x23F0 || r == 0x23F3,
		r >= 0x25FD && r <= 0x25FE,
		r >= 0x2614 && r <= 0x2615,
		r >= 0x2648 && r <= 0x2653,
		r == 0x267F || r == 0x2693,
		r == 0x26A1,
		r == 0x26AA || r == 0x26AB,
		r == 0x26BD || r == 0x26BE,
		r == 0x26C4 || r == 0x26C5,
		r == 0x26CE || r == 0x26D4 || r == 0x26EA,
		r == 0x26F2 || r == 0x26F3 || r == 0x26F5 || r == 0x26FA || r == 0x26FD,
		r == 0x2705,
		r == 0x270A || r == 0x270B,
		r == 0x2728,
		r == 0x274C || r == 0x274E,
		r >= 0x2753 && r <= 0x2755,
		r == 0x2757,
		r >= 0x2795 && r <= 0x2797,
		r == 0x27B0 || r == 0x27BF,
		r == 0x2B1B || r == 0x2B1C,
		r == 0x2B50 || r == 0x2B55:
		return true
	}
	return false
}

// firstRune returns the rune used to choose a face for a cell: the explicit
// rune, or the first rune of a cluster.
func firstRune(ch rune, text string) rune {
	if ch != 0 {
		return ch
	}
	if text == "" {
		return 0
	}
	r, _ := utf8.DecodeRuneInString(text)
	return r
}

// faceFor returns the primary face when it has a glyph for r, otherwise the
// first fallback font that does. Results are cached per rune; a nil entry
// means the primary face.
func (r *Renderer) faceFor(ch rune) font.Face {
	if face, ok := r.runeFace[ch]; ok {
		return face
	}
	face := r.face
	if !hasGlyph(r.font, ch) {
		for i, fb := range r.fallbackFonts {
			if hasGlyph(fb, ch) {
				face = r.fallbackFaces[i]
				break
			}
		}
	}
	if len(r.runeFace) >= maxGlyphs {
		clear(r.runeFace)
	}
	r.runeFace[ch] = face
	return face
}

// hasGlyph reports whether f has a real glyph for r. Glyph index zero is the
// .notdef entry, which several fonts return without an error for a missing
// rune.
func hasGlyph(f *opentype.Font, r rune) bool {
	if f == nil {
		return false
	}
	var buf sfnt.Buffer
	g, err := f.GlyphIndex(&buf, r)
	return err == nil && g != 0
}

func (r *Renderer) rasterize(face font.Face, text string, ch rune, cells int) *image.Alpha {
	w := r.cellW * cells
	if w < 1 {
		w = 1
	}
	if text == "" {
		text = string(ch)
	}
	mask := image.NewAlpha(image.Rect(0, 0, w, r.cellH))
	d := font.Drawer{
		Dst:  mask,
		Src:  image.White,
		Face: face,
		Dot:  fixed.P(0, r.ascent),
	}
	d.DrawString(text)
	return mask
}

func (r *Renderer) uniform(c color.NRGBA) *image.Uniform {
	if u, ok := r.uniforms[c]; ok {
		return u
	}
	if len(r.uniforms) >= maxUniforms {
		clear(r.uniforms)
	}
	u := image.NewUniform(c)
	r.uniforms[c] = u
	return u
}

// drawImages composites inline images over the cells. The caller marks a full
// frame when placements change; damaged-row frames redraw the visible image
// pixels so a partially repainted row cannot punch a hole through an image.
func (r *Renderer) drawImages(images []Image, first int, bounds image.Rectangle) {
	if len(images) == 0 {
		return
	}
	r.imageOrder = append(r.imageOrder[:0], images...)
	sort.SliceStable(r.imageOrder, func(i, j int) bool {
		if r.imageOrder[i].Z != r.imageOrder[j].Z {
			return r.imageOrder[i].Z < r.imageOrder[j].Z
		}
		return r.imageOrder[i].ID < r.imageOrder[j].ID
	})
	for _, im := range r.imageOrder {
		if im.Src == nil {
			continue
		}
		width, height := im.Width, im.Height
		if width <= 0 {
			width = im.Cols * r.cellW
		}
		if height <= 0 {
			height = im.Rows * r.cellH
		}
		if width <= 0 || height <= 0 {
			continue
		}
		y := (im.Row - first) * r.cellH
		if y >= bounds.Max.Y || y+height <= bounds.Min.Y {
			continue
		}
		dst := image.Rect(
			im.Col*r.cellW+im.X,
			y+im.Y,
			im.Col*r.cellW+im.X+width,
			y+im.Y+height,
		)
		scaled := r.scaledImage(im, width, height)
		draw.Draw(r.img, dst, scaled, scaled.Bounds().Min, draw.Over)
	}
}

// VirtualKey identifies one virtual placement source.
type VirtualKey struct {
	ID, PlacementID uint32
}

// drawVirtualCell draws the cell-sized slice of a virtual image. The full image
// is scaled once through the normal image cache, then the (row,column) slice is
// blitted into the cell so overlapping cell changes and scrollback clipping work.
func (r *Renderer) drawVirtualCell(v VirtualImage, row, col uint16, dst image.Rectangle) {
	if int(row) >= v.Rows || int(col) >= v.Cols {
		return
	}
	width := v.Cols * r.cellW
	height := v.Rows * r.cellH
	if width <= 0 || height <= 0 {
		return
	}
	scaled := r.scaledImage(Image{
		ID: v.ID, PlacementID: v.PlacementID, Virtual: true, Src: v.Src, Width: width, Height: height,
	}, width, height)
	if scaled == nil {
		return
	}
	sx := int(col) * r.cellW
	sy := int(row) * r.cellH
	b := scaled.Bounds()
	src := image.Rect(sx+b.Min.X, sy+b.Min.Y, sx+b.Min.X+r.cellW, sy+b.Min.Y+r.cellH)
	if src.Min.X >= b.Max.X || src.Min.Y >= b.Max.Y {
		return
	}
	src = src.Intersect(b)
	if src.Empty() {
		return
	}
	draw.Draw(r.img, dst, scaled, src.Min, draw.Over)
}

// scaledImage returns the placement at its display size, caching the result
// across frames and damage repaints. The cache is bounded by bytes and entry
// count and evicts least-recently-used entries first.
func (r *Renderer) scaledImage(im Image, width, height int) *image.RGBA {
	srcBounds := im.Src.Bounds()
	if srcBounds.Dx() == width && srcBounds.Dy() == height {
		if rgba, ok := im.Src.(*image.RGBA); ok {
			return rgba
		}
	}
	if im.ID != 0 {
		key := scaledImageKey{id: im.ID, generation: im.Generation, placementID: im.PlacementID, virtual: im.Virtual, width: width, height: height}
		if elem, ok := r.imageCache[key]; ok {
			r.imageLRU.MoveToFront(elem)
			return elem.Value.(*scaledImageEntry).img
		}
		dst := image.NewRGBA(image.Rect(0, 0, width, height))
		xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), im.Src, srcBounds, draw.Src, nil)
		r.putScaledImage(key, dst)
		return dst
	}
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), im.Src, srcBounds, draw.Src, nil)
	return dst
}

// putScaledImage inserts a scaled placement and evicts LRU entries until both
// the byte budget and the entry cap hold. A single image larger than the budget
// evicts itself, which is intentional: it is still returned to the caller.
func (r *Renderer) putScaledImage(key scaledImageKey, img *image.RGBA) {
	if r.imageLRU == nil {
		r.imageLRU = list.New()
	}
	if r.imageLimit <= 0 {
		r.imageLimit = maxScaledImageBytes
	}
	size := len(img.Pix)
	elem := r.imageLRU.PushFront(&scaledImageEntry{key: key, img: img, size: size})
	r.imageCache[key] = elem
	r.imageBytes += size
	for r.imageLRU.Len() > 0 && (r.imageBytes > r.imageLimit || r.imageLRU.Len() > maxScaledImages) {
		r.evictScaledImage(r.imageLRU.Back())
	}
}

// evictScaledImage removes one cache element from both the list and the map.
func (r *Renderer) evictScaledImage(elem *list.Element) {
	if elem == nil {
		return
	}
	entry := elem.Value.(*scaledImageEntry)
	r.imageLRU.Remove(elem)
	delete(r.imageCache, entry.key)
	r.imageBytes -= entry.size
}

// pruneScaledImages drops cached placements that are no longer in the view, so
// deleting or scrolling an image away releases its scaled copy instead of
// waiting for the LRU to turn it over.
func (r *Renderer) pruneScaledImages(images []Image) {
	if len(r.imageCache) == 0 {
		return
	}
	if len(images) == 0 {
		for r.imageLRU.Len() > 0 {
			r.evictScaledImage(r.imageLRU.Back())
		}
		return
	}
	if r.imagePresent == nil {
		r.imagePresent = make(map[uint32]struct{}, len(images))
	} else {
		clear(r.imagePresent)
	}
	for _, im := range images {
		if im.ID != 0 {
			r.imagePresent[im.ID] = struct{}{}
		}
	}
	for elem := r.imageLRU.Back(); elem != nil; {
		prev := elem.Prev()
		if entry := elem.Value.(*scaledImageEntry); entry.key.id != 0 {
			if _, ok := r.imagePresent[entry.key.id]; !ok {
				r.evictScaledImage(elem)
			}
		}
		elem = prev
	}
}

func (r *Renderer) drawCursor(s ScreenSource, def vt.Color, hollow bool) {
	cur := s.Cursor()
	cols, rows := s.Size()
	if !cur.Visible || cur.X < 0 || cur.X >= cols || cur.Y < 0 || cur.Y >= rows {
		return
	}
	x0 := cur.X * r.cellW
	y0 := cur.Y * r.cellH
	// A wide glyph gets a wide cursor. If the cursor sits on the continuation
	// cell, cover the base cell instead of half a glyph.
	cw := r.cellW
	if cells := s.Row(cur.Y); cur.X < len(cells) {
		switch cells[cur.X].Width {
		case 2:
			cw = 2 * r.cellW
		case 0:
			if cur.X > 0 {
				x0 -= r.cellW
				cw = 2 * r.cellW
			}
		}
	}
	rect := image.Rect(x0, y0, x0+cw, y0+r.cellH)
	c := resolve(s, def, vt.RGBColor(0xff, 0xff, 0xff))

	if hollow {
		// An unfocused cursor is an outline around the whole cell. A hollow
		// bar or underline would be too small to read, so every style uses the
		// same marker; the configured style belongs to the focused pane.
		t := r.cellW / 12
		if t < 1 {
			t = 1
		}
		if t > 2 {
			t = 2
		}
		if cw < 2*t || r.cellH < 2*t {
			t = 1
		}
		strokeRect(r.img, rect, c, t)
		return
	}

	switch cur.Style {
	case vt.CursorBlock:
		blendRect(r.img, rect, c, 150)
	case vt.CursorUnderline:
		h := r.cellH / 8
		if h < 2 {
			h = 2
		}
		fillRect(r.img, image.Rect(x0, y0+r.cellH-h, x0+cw, y0+r.cellH), c)
	case vt.CursorBar:
		w := r.cellW / 6
		if w < 2 {
			w = 2
		}
		fillRect(r.img, image.Rect(x0, y0, x0+w, y0+r.cellH), c)
	}
}

func resolve(s ScreenSource, c, def vt.Color) color.NRGBA {
	if c.Mode == vt.ColorDefault {
		c = def
	}
	switch c.Mode {
	case vt.ColorDefault:
		return color.NRGBA{A: 255}
	case vt.ColorIndexed:
		return toNRGBA(s.PaletteColor(c.Index()))
	case vt.ColorRGB:
		return toNRGBA(c)
	}
	return color.NRGBA{A: 255}
}

func toNRGBA(c vt.Color) color.NRGBA {
	return color.NRGBA{R: c.R, G: c.G, B: c.B, A: 255}
}

func fillRect(dst *image.RGBA, rect image.Rectangle, c color.NRGBA) {
	rect = rect.Intersect(dst.Bounds())
	if rect.Empty() {
		return
	}
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		i := dst.PixOffset(rect.Min.X, y)
		for x := rect.Min.X; x < rect.Max.X; x++ {
			dst.Pix[i] = c.R
			dst.Pix[i+1] = c.G
			dst.Pix[i+2] = c.B
			dst.Pix[i+3] = c.A
			i += 4
		}
	}
}

// strokeRect draws a t-pixel outline just inside rect.
func strokeRect(dst *image.RGBA, rect image.Rectangle, c color.NRGBA, t int) {
	b := rect.Intersect(dst.Bounds())
	if t < 1 || b.Empty() {
		return
	}
	if limit := min(b.Dx(), b.Dy()) / 2; t > limit {
		t = limit
	}
	if t < 1 {
		return
	}
	fillRect(dst, image.Rect(b.Min.X, b.Min.Y, b.Max.X, b.Min.Y+t), c)
	fillRect(dst, image.Rect(b.Min.X, b.Max.Y-t, b.Max.X, b.Max.Y), c)
	fillRect(dst, image.Rect(b.Min.X, b.Min.Y+t, b.Min.X+t, b.Max.Y-t), c)
	fillRect(dst, image.Rect(b.Max.X-t, b.Min.Y+t, b.Max.X, b.Max.Y-t), c)
}

func blendRect(dst *image.RGBA, rect image.Rectangle, c color.NRGBA, alpha uint8) {
	rect = rect.Intersect(dst.Bounds())
	if rect.Empty() {
		return
	}
	a := uint32(alpha)
	inv := 255 - a
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		i := dst.PixOffset(rect.Min.X, y)
		for x := rect.Min.X; x < rect.Max.X; x++ {
			dst.Pix[i] = uint8((uint32(c.R)*a + uint32(dst.Pix[i])*inv) / 255)
			dst.Pix[i+1] = uint8((uint32(c.G)*a + uint32(dst.Pix[i+1])*inv) / 255)
			dst.Pix[i+2] = uint8((uint32(c.B)*a + uint32(dst.Pix[i+2])*inv) / 255)
			i += 4
		}
	}
}

func drawUnderline(dst *image.RGBA, rect image.Rectangle, c color.NRGBA, style vt.UnderlineStyle) {
	if rect.Empty() {
		return
	}
	h := rect.Dy() / 12
	if h < 1 {
		h = 1
	}
	if h > 3 {
		h = 3
	}
	y := rect.Max.Y - h - 1
	if y < rect.Min.Y {
		y = rect.Min.Y
	}
	switch style {
	case vt.UnderlineNone:
		// AttrUnderline is cleared for this style; nothing to draw.
	case vt.UnderlineSingle:
		fillRect(dst, image.Rect(rect.Min.X, y, rect.Max.X, y+h), c)
	case vt.UnderlineDouble:
		// Two solid rows with a one-row gap between them.
		if top := y - h - 1; top >= rect.Min.Y {
			fillRect(dst, image.Rect(rect.Min.X, top, rect.Max.X, top+h), c)
		}
		fillRect(dst, image.Rect(rect.Min.X, y, rect.Max.X, y+h), c)
	case vt.UnderlineCurly:
		drawCurlyUnderline(dst, rect, c, h, y)
	case vt.UnderlineDotted:
		drawDashedUnderline(dst, rect, c, h, y, max(1, h), max(3, h*4))
	case vt.UnderlineDashed:
		dash := max(2, h*3)
		drawDashedUnderline(dst, rect, c, h, y, dash, dash+max(1, h))
	}
}

// drawCurlyUnderline draws a triangle-wave zigzag scaled to the cell height.
// Each column gets a vertical segment so the wave stays visible at small font
// sizes.
func drawCurlyUnderline(dst *image.RGBA, rect image.Rectangle, c color.NRGBA, h, y int) {
	amp := min(h+1, max(1, rect.Dy()/8))
	if amp < 1 {
		amp = 1
	}
	period := 4 * amp
	if period < 4 {
		period = 4
	}
	mid := period / 2
	for x := rect.Min.X; x < rect.Max.X; x++ {
		phase := (x - rect.Min.X) % period
		var dy int
		if phase < mid {
			dy = -(phase * amp) / mid
		} else {
			dy = -((period - phase) * amp) / mid
		}
		top := y + dy
		if top < rect.Min.Y {
			top = rect.Min.Y
		}
		if top+h > rect.Max.Y {
			top = rect.Max.Y - h
		}
		fillRect(dst, image.Rect(x, top, x+1, top+h), c)
	}
}

// drawDashedUnderline draws dashes of dashWidth pixels separated so that the
// cycle is stride pixels. Dotted underlines use the same primitive with a
// shorter dash, which keeps both patterns distinguishable at every size.
func drawDashedUnderline(dst *image.RGBA, rect image.Rectangle, c color.NRGBA, h, y, dashWidth, stride int) {
	if dashWidth < 1 {
		dashWidth = 1
	}
	if stride <= dashWidth {
		stride = dashWidth + 1
	}
	for x := rect.Min.X; x < rect.Max.X; x += stride {
		end := x + dashWidth
		if end > rect.Max.X {
			end = rect.Max.X
		}
		fillRect(dst, image.Rect(x, y, end, y+h), c)
	}
}
