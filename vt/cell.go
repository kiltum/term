package vt

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// Cell is one grid position.
type Cell struct {
	Rune      rune
	Width     uint8 // 0 = continuation of a wide cell to the left; 1 or 2 otherwise
	Attr      Attr
	Underline UnderlineStyle
	FG        Color
	BG        Color
	UL        Color
	Cluster   uint32 // 0 = the cell is exactly Rune; otherwise index in cluster table
	Link      uint32 // 0 = no hyperlink; otherwise index in hyperlink table

	// Kitty Unicode placeholder placement. Image is the kitty image id encoded
	// by the placeholder's foreground color; Placement is the optional virtual
	// placement id encoded by the underline color. ImageRow/ImageCol select the
	// cell's slice of the image. A cell with Image != 0 carries no text.
	Image     uint32
	Placement uint32
	ImageRow  uint16
	ImageCol  uint16
}

// IsContinuation reports whether the cell is the second half of a wide glyph.
func (c Cell) IsContinuation() bool { return c.Width == 0 }

// Cluster table. Multi-rune grapheme clusters (combining marks, ZWJ emoji,
// flags) are rare, so cells store an index instead of a string.

const (
	// maxClusters bounds the number of distinct clusters retained.
	maxClusters = 8192
	// maxClusterBytes bounds the UTF-8 length of one grapheme cluster. A
	// runaway combining-mark stream must not grow a single cell without bound.
	maxClusterBytes = 1024
	// maxClusterRunes bounds the rune count of one grapheme cluster.
	maxClusterRunes = 256
	// maxClusterTableBytes bounds the total bytes retained by the table, which
	// is lower than maxClusters*maxClusterBytes on purpose.
	maxClusterTableBytes = 1 << 20
)

type clusterTable struct {
	index  map[string]uint32
	values []string
	bytes  int
}

func newClusterTable() *clusterTable {
	return &clusterTable{index: map[string]uint32{}}
}

// intern returns a stable, non-zero id for s, or 0 if s is empty or the table
// limits would be exceeded.
func (t *clusterTable) intern(s string) uint32 {
	if s == "" {
		return 0
	}
	if id, ok := t.index[s]; ok {
		return id
	}
	if len(s) > maxClusterBytes {
		return 0
	}
	// Runes are never more numerous than bytes, so the rune count only needs
	// to be computed when the byte length alone cannot rule it out.
	if len(s) > maxClusterRunes && utf8.RuneCountInString(s) > maxClusterRunes {
		return 0
	}
	if len(t.values) >= maxClusters || t.bytes+len(s) > maxClusterTableBytes {
		return 0
	}
	id := uint32(len(t.values) + 1)
	// Clone before storing: callers may pass a view over a reusable buffer,
	// and both the slice and the map key must own their bytes.
	s = strings.Clone(s)
	t.values = append(t.values, s)
	t.index[s] = id
	t.bytes += len(s)
	return id
}

// clear resets the table. The screen owner calls it when the grid is reset so
// cluster ids cannot outlive the cells that reference them.
func (t *clusterTable) clear() {
	for i := range t.values {
		t.values[i] = ""
	}
	t.values = t.values[:0]
	clear(t.index)
	t.bytes = 0
}

func (t *clusterTable) get(id uint32) string {
	if id == 0 || int(id-1) >= len(t.values) {
		return ""
	}
	return t.values[id-1]
}

// Hyperlink is the target of an OSC 8 link.
type Hyperlink struct {
	Params string
	URI    string
}

const (
	// maxLinks bounds the number of distinct hyperlinks retained.
	maxLinks = 1024
	// maxLinkURIBytes bounds a stored URI.
	maxLinkURIBytes = 2048
	// maxLinkParamsBytes bounds the OSC 8 params component.
	maxLinkParamsBytes = 2048
	// maxLinkTableBytes bounds the total bytes retained by the link table.
	maxLinkTableBytes = 1 << 20
)

type linkTable struct {
	index  map[Hyperlink]uint32
	values []Hyperlink
	bytes  int
}

func newLinkTable() *linkTable {
	return &linkTable{index: map[Hyperlink]uint32{}}
}

// intern returns a stable, non-zero id for l, or 0 when the link must not be
// stored. Components are sanitized first, and only allowlisted URI schemes are
// accepted (http, https, mailto).
func (t *linkTable) intern(l Hyperlink) uint32 {
	l.URI = sanitizeLinkComponent(l.URI)
	l.Params = sanitizeLinkComponent(l.Params)
	if l.URI == "" || !hyperlinkSchemeAllowed(l.URI) {
		return 0
	}
	if len(l.URI) > maxLinkURIBytes || len(l.Params) > maxLinkParamsBytes {
		return 0
	}
	if id, ok := t.index[l]; ok {
		return id
	}
	if len(t.values) >= maxLinks || t.bytes+len(l.URI)+len(l.Params) > maxLinkTableBytes {
		return 0
	}
	id := uint32(len(t.values) + 1)
	// Clone before storing: the sanitized components are usually views into the
	// OSC payload buffer, so keeping them would retain the whole (up to 1 MiB)
	// sequence for the table's lifetime. Both the slice and the map key must
	// own their bytes.
	l.URI = strings.Clone(l.URI)
	l.Params = strings.Clone(l.Params)
	t.values = append(t.values, l)
	t.index[l] = id
	t.bytes += len(l.URI) + len(l.Params)
	return id
}

// clear resets the table. The screen owner calls it when the grid is reset so
// link ids cannot outlive the cells that reference them.
func (t *linkTable) clear() {
	for i := range t.values {
		t.values[i] = Hyperlink{}
	}
	t.values = t.values[:0]
	clear(t.index)
	t.bytes = 0
}

func (t *linkTable) get(id uint32) (Hyperlink, bool) {
	if id == 0 || int(id-1) >= len(t.values) {
		return Hyperlink{}, false
	}
	return t.values[id-1], true
}

// hyperlinkSchemeAllowed reports whether uri starts with one of the schemes
// docs/SECURITY.md permits for OSC 8 links. Schemes are matched
// case-insensitively. Everything else, including file: and javascript:, is
// rejected.
func hyperlinkSchemeAllowed(uri string) bool {
	i := strings.IndexByte(uri, ':')
	if i <= 0 {
		return false
	}
	scheme := uri[:i]
	return strings.EqualFold(scheme, "http") ||
		strings.EqualFold(scheme, "https") ||
		strings.EqualFold(scheme, "mailto")
}

// sanitizeLinkComponent strips control and bidirectional formatting runes from
// an OSC 8 URI or params string before it is stored. It returns s unchanged
// when nothing needs stripping.
func sanitizeLinkComponent(s string) string {
	clean := true
	for _, r := range s {
		if isUnsafeLinkRune(r) {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if isUnsafeLinkRune(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// isUnsafeLinkRune reports whether r must not be stored in a hyperlink.
func isUnsafeLinkRune(r rune) bool {
	if unicode.IsControl(r) {
		return true
	}
	switch r {
	case 0x061c, // ARABIC LETTER MARK
		0x200e, // LEFT-TO-RIGHT MARK
		0x200f, // RIGHT-TO-LEFT MARK
		0x202a, // LEFT-TO-RIGHT EMBEDDING
		0x202b, // RIGHT-TO-LEFT EMBEDDING
		0x202c, // POP DIRECTIONAL FORMATTING
		0x202d, // LEFT-TO-RIGHT OVERRIDE
		0x202e, // RIGHT-TO-LEFT OVERRIDE
		0x2066, // LEFT-TO-RIGHT ISOLATE
		0x2067, // RIGHT-TO-LEFT ISOLATE
		0x2068, // FIRST STRONG ISOLATE
		0x2069: // POP DIRECTIONAL ISOLATE
		return true
	}
	return false
}

// isSingleCluster reports whether s is exactly one grapheme cluster.
func isSingleCluster(s string) bool {
	if s == "" {
		return false
	}
	g := uniseg.NewGraphemes(s)
	if !g.Next() {
		return false
	}
	return g.Str() == s
}

// singleClusterWidth reports whether s is exactly one grapheme cluster and, if
// so, its cell width. It performs one segmentation pass, which is cheaper than
// calling isSingleCluster followed by clusterWidth on a growing cluster.
func singleClusterWidth(s string) (uint8, bool) {
	if s == "" {
		return 0, false
	}
	_, rest, w, _ := uniseg.FirstGraphemeClusterInString(s, -1)
	if rest != "" {
		return 0, false
	}
	if w < 0 {
		return 0, true
	}
	if w > 2 {
		w = 2
	}
	return uint8(w), true
}

// clusterWidth returns the number of cells a grapheme cluster occupies.
func clusterWidth(s string) uint8 {
	if s == "" {
		return 0
	}
	if len(s) == 1 && s[0] < 0x7f {
		return 1
	}
	w := uniseg.StringWidth(s)
	if w < 0 {
		return 0
	}
	if w > 2 {
		return 2
	}
	return uint8(w)
}

// runeWidth returns the number of cells a single rune occupies.
func runeWidth(r rune) uint8 {
	if r < 0x20 || (r >= 0x7f && r < 0xa0) {
		return 0
	}
	if r < 0x300 {
		// Zero-width format characters must not occupy a cell.
		switch {
		case r == 0x061c,
			r >= 0x200b && r <= 0x200f,
			r >= 0x202a && r <= 0x202e,
			r >= 0x2060 && r <= 0x2064,
			r >= 0x2066 && r <= 0x2069:
			return 0
		}
		return 1
	}
	// Regional indicators are width 1 each; a pair forms a width-2 flag when
	// clustering is enabled. uniseg reports 2 for a lone indicator, which
	// disagrees with line editors that use wcwidth.
	if r >= 0x1F1E6 && r <= 0x1F1FF {
		return 1
	}
	// Fast path for East Asian wide characters; uniseg handles emoji,
	// variation selectors and the remaining ambiguous cases.
	if isWideRune(r) {
		return 2
	}
	w := uniseg.StringWidth(string(r))
	if w < 0 {
		return 0
	}
	if w > 2 {
		return 2
	}
	return uint8(w)
}

// isWideRune reports whether r is in a range that is always double-width.
func isWideRune(r rune) bool {
	switch {
	case r >= 0x1100 && r <= 0x115f,
		r == 0x2329 || r == 0x232a,
		r >= 0x2e80 && r <= 0xa4cf && r != 0x303f,
		r >= 0xac00 && r <= 0xd7a3,
		r >= 0xf900 && r <= 0xfaff,
		r >= 0xfe10 && r <= 0xfe19,
		r >= 0xfe30 && r <= 0xfe6f,
		r >= 0xff00 && r <= 0xff60,
		r >= 0xffe0 && r <= 0xffe6,
		r >= 0x20000 && r <= 0x3fffd:
		return true
	}
	return false
}

// firstRune returns the first rune of s.
func firstRune(s string) rune {
	r, _ := utf8.DecodeRuneInString(s)
	return r
}
