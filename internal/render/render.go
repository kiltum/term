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
	"math"
	"sync"
	"sync/atomic"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/opentype"

	"github.com/kiltum/term/internal/selection"
	"github.com/kiltum/term/vt"
)

// maxCellHeight bounds the cell height a line-height multiplier may produce.
// A taller cell buys nothing but oversized glyph masks, and the limit turns a
// mistyped multiplier into a clear startup error instead of an allocation
// failure.
const maxCellHeight = 4096

const maxDocumentCol = 1 << 30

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
	// TransparentBackground leaves cells that use the default background
	// transparent instead of painting the theme background. The UI uses it
	// when a window background image is shown behind the panes; explicit cell
	// backgrounds, glyphs, selections and the cursor stay opaque.
	TransparentBackground bool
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

// Renderer owns a software frame buffer and a glyph cache.
type Renderer struct {
	fontPx int
	// font is the parsed font backing face. The sfnt font keeps the caller's
	// font data alive and immutable for as long as the face is used.
	font *opentype.Font
	face font.Face
	// boldFace/italicFace/boldItalicFace are optional style faces. A nil entry
	// means the primary face is used (bold is synthesized by a second pass).
	boldFace       *styleFace
	italicFace     *styleFace
	boldItalicFace *styleFace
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
	glyphBytes int
	glyphLimit int
	uniforms   map[color.NRGBA]*image.Uniform
	// fallbackFaces/fallbackFonts are the ordered fallback chain. runeFace
	// caches which face (nil = primary) serves each first rune.
	fallbackFaces []font.Face
	fallbackFonts []*opentype.Font
	runeFace      map[rune]font.Face
	// runeStyleFace caches the face (and whether bold must be synthesized)
	// for styled first runes.
	runeStyleFace map[faceKey]faceChoice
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
	// per-frame allocation; imagePresent is the matching scratch set for normal
	// placements and virtualPresent for Unicode-placeholder sources.
	imageOrder     []Image
	imagePresent   map[uint32]struct{}
	virtualPresent map[VirtualKey]struct{}
	// virtualExact/virtualAny are the per-frame lookup maps for placeholder
	// cells, reused instead of allocated on every frame that has virtual images.
	virtualExact map[VirtualKey]*VirtualImage
	virtualAny   map[uint32]*VirtualImage
	// paintedRows marks the viewport rows repainted by the current frame, so
	// image compositing only re-blends the parts of a placement that were
	// cleared and redrawn.
	paintedRows []bool
	// virtualScratch is the reusable cell-sized buffer for drawing one cell of
	// an oversized virtual placement.
	virtualScratch *image.RGBA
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

// StyleFont selects one alternate face for bold, italic or bold-italic text.
// Empty Data uses the primary face for that style; Index selects a face inside
// a collection and must be zero for a single-face font.
type StyleFont struct {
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
	// clusters keep the existing per-cell path. Bold and italic runs stay on
	// the per-cell path so their style faces are used.
	Ligatures bool
	// BoldFont, ItalicFont and BoldItalicFont select alternate style faces.
	// Empty data leaves the style to the primary face.
	BoldFont       StyleFont
	ItalicFont     StyleFont
	BoldItalicFont StyleFont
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
			face:      shapeFace,
			sfnt:      sfntFont,
			shaped:    make(map[string]shapedRun, 64),
			masks:     make(map[string]*image.Alpha, 32),
			covered:   make(map[rune]bool, 128),
			maskLimit: maxLigatureMaskBytes,
		}
	}

	fallbackFaces, fallbackFonts, err := parseFallbackFonts(opts.FallbackFonts, fontPx)
	if err != nil {
		_ = face.Close()
		return nil, err
	}
	boldFace, italicFace, boldItalicFace, err := parseStyleFaces(opts, fontPx)
	if err != nil {
		_ = face.Close()
		for _, fb := range fallbackFaces {
			_ = fb.Close()
		}
		return nil, err
	}

	r := &Renderer{
		fontPx:         fontPx,
		font:           f,
		face:           face,
		boldFace:       boldFace,
		italicFace:     italicFace,
		boldItalicFace: boldItalicFace,
		fallbackFaces:  fallbackFaces,
		fallbackFonts:  fallbackFonts,
		runeFace:       make(map[rune]font.Face),
		runeStyleFace:  make(map[faceKey]faceChoice),
		colorGlyph:     opts.ColorGlyph,
		invalidate:     opts.Invalidate,
		colorGlyphs:    make(map[glyphKey]*image.RGBA),
		colorMiss:      make(map[glyphKey]struct{}),
		colorPending:   make(map[glyphKey]bool),
		ascent:         ascent,
		cellW:          cellW,
		cellH:          cellH,
		lastCursorY:    -1,
		glyphs:         make(map[glyphKey]*image.Alpha),
		glyphLRU:       list.New(),
		glyphElems:     make(map[glyphKey]*list.Element),
		glyphLimit:     maxGlyphMaskBytes,
		uniforms:       make(map[color.NRGBA]*image.Uniform),
		imageCache:     make(map[scaledImageKey]*list.Element),
		imageLRU:       list.New(),
		imageLimit:     maxScaledImageBytes,
		lig:            lig,
	}
	if r.colorGlyph != nil && r.invalidate != nil {
		r.colorCh = make(chan colorJob, 64)
		r.colorStop = make(chan struct{})
		go r.colorWorker()
	}
	return r, nil
}

// Close releases the font face and drops the parsed font and caches. The
// renderer must not be drawn after Close.
func (r *Renderer) Close() error {
	var err error
	if r.face != nil {
		err = r.face.Close()
		r.face = nil
	}
	for _, sf := range []*styleFace{r.boldFace, r.italicFace, r.boldItalicFace} {
		if sf != nil && sf.face != nil {
			_ = sf.face.Close()
		}
	}
	r.boldFace, r.italicFace, r.boldItalicFace = nil, nil, nil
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
	r.glyphBytes = 0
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
	// drawing the current set. Virtual placeholder sources are part of the view
	// too: a placeholder-only frame has no view.Images, so pruning without them
	// would drop and rescale the whole virtual canvas on every frame.
	r.pruneScaledImages(view.Images, view.VirtualImages)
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

	// Mark the viewport rows this frame repaints. Partial frames clear and
	// redraw only these rows, so image compositing must touch only their pixel
	// bands; re-blending a translucent image over an untouched row would keep
	// accumulating alpha every cursor-blink frame.
	painted := r.paintedRows
	if cap(painted) < imgRows {
		painted = make([]bool, imgRows)
		r.paintedRows = painted
	} else {
		painted = painted[:imgRows]
		clear(painted)
	}
	for _, y := range rows {
		if y >= 0 && y < imgRows {
			painted[y] = true
		}
	}

	var virtualExact map[VirtualKey]*VirtualImage
	var virtualAny map[uint32]*VirtualImage
	if len(view.VirtualImages) > 0 {
		if r.virtualExact == nil {
			r.virtualExact = make(map[VirtualKey]*VirtualImage, len(view.VirtualImages))
			r.virtualAny = make(map[uint32]*VirtualImage, len(view.VirtualImages))
		} else {
			clear(r.virtualExact)
			clear(r.virtualAny)
		}
		virtualExact, virtualAny = r.virtualExact, r.virtualAny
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

	st := &rowDraw{
		s:            s,
		cols:         cols,
		screenRows:   screenRows,
		scrollback:   scrollback,
		offset:       offset,
		bounds:       bounds,
		bgDefault:    bgDefault,
		bgDef:        bgDef,
		fgDef:        fgDef,
		reverse:      reverse,
		transparent:  view.TransparentBackground,
		virtualExact: virtualExact,
		virtualAny:   virtualAny,
		sel:          sel,
		hasSel:       hasSel,
		selAccent:    selAccent,
		searchHits:   searchHits,
		currentHits:  currentHits,
		cursorRow:    cur.Y,
		cursorX:      cur.X,
		hasCursor:    cur.Visible && offset == 0,
	}
	for _, y := range rows {
		if y < 0 || y >= imgRows {
			continue
		}
		r.drawRow(y, st)
	}

	r.drawImages(view.Images, first, bounds, painted)
	if cursorDrawn {
		r.drawCursor(s, cursorDef, bgDefault, view.TransparentBackground, view.CursorHollow)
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
