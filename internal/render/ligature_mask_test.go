package render

import (
	"testing"

	"golang.org/x/image/math/fixed"
)

// TestLigatureMaskIncludesFinalOverhang guards the right edge of a shaped run:
// shaped advances and side bearings can put the final glyph's ink beyond the
// run's cell span. The mask must widen instead of clipping the last character.
func TestLigatureMaskIncludesFinalOverhang(t *testing.T) {
	r, err := NewWithOptions(Options{FontPx: 16, Ligatures: true})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if r.lig == nil {
		t.Fatal("ligature state not initialized")
	}
	gid, err := r.lig.sfnt.GlyphIndex(&r.lig.buf, 'n')
	if err != nil {
		t.Fatal(err)
	}
	base := 2 * r.cellW
	sr := shapedRun{
		changed: true,
		glyphs: []ligatureGlyph{
			{gid: gid},
			{gid: gid, offset: fixed.Point26_6{X: fixed.I(base + 4)}},
		},
	}
	mask := r.ligatureMask("nn", sr)
	if mask == nil {
		t.Fatal("ligature mask is nil")
	}
	if got := mask.Bounds().Dx(); got <= base {
		t.Fatalf("mask width = %d, want > %d (final glyph overhang would be clipped)", got, base)
	}
	right := -1
	for y := mask.Bounds().Min.Y; y < mask.Bounds().Max.Y; y++ {
		for x := mask.Bounds().Min.X; x < mask.Bounds().Max.X; x++ {
			if mask.AlphaAt(x, y).A != 0 && x > right {
				right = x
			}
		}
	}
	if right <= base {
		t.Fatalf("final glyph ink ends at %d, want beyond the %d-cell span", right, 2)
	}
}
