package render

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf8"

	"github.com/kiltum/term/internal/fonts"
	"github.com/kiltum/term/vt"
	"golang.org/x/image/math/fixed"
)

// ligatureFontData loads an installed font with programming ligatures. The
// test is skipped on machines without one; ligature behavior is opt-in.
func ligatureFontData(t *testing.T) []byte {
	t.Helper()
	home, _ := os.UserHomeDir()
	paths := []string{
		filepath.Join(home, "Library/Fonts/FiraCode-Regular.ttf"),
		"/Library/Fonts/FiraCode-Regular.ttf",
		"/usr/share/fonts/truetype/firacode/FiraCode-Regular.ttf",
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err == nil {
			return data
		}
	}
	t.Skip("Fira Code is not installed")
	return nil
}

func TestShapeRunFindsLigature(t *testing.T) {
	data := ligatureFontData(t)
	r, err := NewWithOptions(Options{FontPx: 16, FontData: data, Ligatures: true})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	sr := r.shapeRun("->")
	if !sr.changed {
		t.Fatal("shaping did not detect a ligature in \"->\"")
	}
	mask := r.ligatureMask("->", sr)
	if mask == nil {
		t.Fatal("ligature run produced no mask")
	}
	ink := 0
	for _, a := range mask.Pix {
		if a != 0 {
			ink++
		}
	}
	if ink == 0 {
		t.Fatal("ligature mask is empty")
	}

	// Ordinary text has no substitution and keeps the per-cell path.
	if sr := r.shapeRun("abc"); sr.changed {
		t.Fatal("shaping reported a substitution for \"abc\"")
	}
}

func TestLigatureDrawChangesPixels(t *testing.T) {
	data := ligatureFontData(t)
	s := vt.New(20, 2)
	s.Write([]byte("-> == www"))

	off, err := NewWithOptions(Options{FontPx: 16, FontData: data})
	if err != nil {
		t.Fatal(err)
	}
	defer off.Close()
	on, err := NewWithOptions(Options{FontPx: 16, FontData: data, Ligatures: true})
	if err != nil {
		t.Fatal(err)
	}
	defer on.Close()

	cw, ch := off.CellSize()
	cols, rows := s.Size()
	off.Resize(cols*cw, rows*ch)
	on.Resize(cols*cw, rows*ch)
	off.Draw(s, vt.Damage{Full: true}, View{})
	on.Draw(s, vt.Damage{Full: true}, View{})
	if bytes.Equal(off.Image().Pix, on.Image().Pix) {
		t.Fatal("enabling ligatures did not change the frame")
	}
}

func TestLigaturesWithGoMonoKeepPixels(t *testing.T) {
	s := vt.New(8, 2)
	s.Write([]byte("-> == www\nplain text"))
	off, err := New(16)
	if err != nil {
		t.Fatal(err)
	}
	defer off.Close()
	on, err := NewWithOptions(Options{FontPx: 16, Ligatures: true})
	if err != nil {
		t.Fatal(err)
	}
	defer on.Close()

	cw, ch := off.CellSize()
	cols, rows := s.Size()
	off.Resize(cols*cw, rows*ch)
	on.Resize(cols*cw, rows*ch)
	off.Draw(s, vt.Damage{Full: true}, View{})
	on.Draw(s, vt.Damage{Full: true}, View{})
	if !bytes.Equal(off.Image().Pix, on.Image().Pix) {
		t.Fatal("Go Mono has no ligatures; frames should match")
	}
}

func TestCursorBreaksLigatureRun(t *testing.T) {
	face, err := fonts.Resolve("Fira Code", "", 0)
	if err != nil {
		t.Skip("Fira Code is not installed")
	}
	r, err := NewWithOptions(Options{FontPx: 32, FontData: face.Data, FontIndex: face.Index, Ligatures: true})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	s := vt.New(20, 1)
	s.Write([]byte("...<="))
	r.Resize(20*r.cellW, r.cellH)

	r.Draw(s, vt.Damage{Full: true}, View{})
	if !r.lig.runCells[3] {
		t.Fatal("<= ligature was not built without a cursor")
	}

	// Put the cursor on the '<'. That cell must render as a normal glyph,
	// not as part of the two-cell ligature.
	s.Write([]byte("\x1b[1;4H"))
	r.Draw(s, vt.Damage{Full: true}, View{CursorOn: true})
	if r.lig.runCells[3] {
		t.Fatal("cursor cell is still covered by the ligature mask")
	}
	if r.lig.runCells[4] {
		t.Fatal("the '=' cell should not be covered when its partner is the cursor")
	}
}

// TestLigatureRunAlignsToCellGrid guards the long-run drift bug: HarfBuzz
// advances use the unhinted font metrics (for example 17.23 px) while the
// hinted face's cellW is rounded to whole pixels (17 px). Without scaling to
// the cell grid, a long JSON/code run overlaps its own glyphs and the next run.
func TestLigatureRunAlignsToCellGrid(t *testing.T) {
	data := ligatureFontData(t)
	r, err := NewWithOptions(Options{FontPx: 28, FontData: data, Ligatures: true})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	const text = `:642613,"TombstonesCount":0,"ObjectsInGCCount":1546,"`
	sr := r.shapeRun(text)
	if !sr.changed || len(sr.glyphs) != utf8.RuneCountInString(text) {
		t.Fatalf("shaping = changed %v glyphs %d, want %d glyphs", sr.changed, len(sr.glyphs), utf8.RuneCountInString(text))
	}
	if sr.xScale == 0 {
		t.Fatal("ligature run was not scaled to the cell grid")
	}
	last := sr.glyphs[len(sr.glyphs)-1]
	want := fixed.I((len(sr.glyphs) - 1) * r.cellW)
	if diff := last.offset.X - want; diff < -2 || diff > 2 {
		t.Fatalf("last glyph offset = %d, want %d (diff %d)", last.offset.X, want, diff)
	}
	if mask := r.ligatureMask(text, sr); mask == nil {
		t.Fatal("ligature run produced no mask")
	}
}
