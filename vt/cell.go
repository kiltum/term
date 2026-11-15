package vt

import (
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
}

// IsContinuation reports whether the cell is the second half of a wide glyph.
func (c Cell) IsContinuation() bool { return c.Width == 0 }

// Cluster table. Multi-rune grapheme clusters (combining marks, ZWJ emoji,
// flags) are rare, so cells store an index instead of a string.

const maxClusters = 8192

type clusterTable struct {
	index  map[string]uint32
	values []string
}

func newClusterTable() *clusterTable {
	return &clusterTable{index: map[string]uint32{}}
}

// intern returns a stable, non-zero id for s, or 0 if the table is full.
func (t *clusterTable) intern(s string) uint32 {
	if s == "" {
		return 0
	}
	if id, ok := t.index[s]; ok {
		return id
	}
	if len(t.values) >= maxClusters {
		return 0
	}
	id := uint32(len(t.values) + 1)
	t.values = append(t.values, s)
	t.index[s] = id
	return id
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

const maxLinks = 1024

type linkTable struct {
	index  map[Hyperlink]uint32
	values []Hyperlink
}

func newLinkTable() *linkTable {
	return &linkTable{index: map[Hyperlink]uint32{}}
}

func (t *linkTable) intern(l Hyperlink) uint32 {
	if l.URI == "" {
		return 0
	}
	if id, ok := t.index[l]; ok {
		return id
	}
	if len(t.values) >= maxLinks {
		return 0
	}
	id := uint32(len(t.values) + 1)
	t.values = append(t.values, l)
	t.index[l] = id
	return id
}

func (t *linkTable) get(id uint32) (Hyperlink, bool) {
	if id == 0 || int(id-1) >= len(t.values) {
		return Hyperlink{}, false
	}
	return t.values[id-1], true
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
		case r >= 0x200b && r <= 0x200f,
			r >= 0x202a && r <= 0x202e,
			r >= 0x2060 && r <= 0x2064,
			r >= 0x2066 && r <= 0x2069:
			return 0
		}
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
