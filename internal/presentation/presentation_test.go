package presentation

import (
	"testing"

	"github.com/kiltum/term/vt"
)

func TestCursorColorFor(t *testing.T) {
	green := vt.RGBColor(0, 255, 0)
	red := vt.RGBColor(255, 0, 0)
	o := Options{CursorLayoutColors: map[string]vt.Color{
		"com.apple.keylayout.US":         green,
		"com.apple.keylayout.RussianWin": red,
	}}
	if c, ok := o.CursorColorFor("com.apple.keylayout.US"); !ok || c != green {
		t.Fatalf("US color = %+v ok=%v", c, ok)
	}
	if _, ok := o.CursorColorFor("com.apple.keylayout.Unknown"); ok {
		t.Fatal("unknown layout reported a color")
	}
	// A zero color means unset, even if the key exists.
	o.CursorLayoutColors["zero"] = vt.Color{}
	if _, ok := o.CursorColorFor("zero"); ok {
		t.Fatal("zero color treated as set")
	}
}
