package render

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/kiltum/term/vt"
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
