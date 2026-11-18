package input

import (
	"testing"
	"unicode/utf8"

	"github.com/kiltum/term/vt"
)

func TestEncodeMouseSGR(t *testing.T) {
	modes := vt.Modes{MouseMode: vt.MouseAnyEvent, MouseEncoding: vt.MouseEncodingSGR}
	tests := []struct {
		name string
		ev   MouseEvent
		want string
	}{
		{"left press", MouseEvent{X: 2, Y: 3, Button: MouseLeft, Action: MousePress}, "\x1b[<0;3;4M"},
		{"left release", MouseEvent{X: 2, Y: 3, Button: MouseLeft, Action: MouseRelease}, "\x1b[<0;3;4m"},
		{"ctrl right", MouseEvent{X: 0, Y: 0, Button: MouseRight, Action: MousePress, Mods: Ctrl}, "\x1b[<18;1;1M"},
		{"wheel up", MouseEvent{X: 5, Y: 2, Button: MouseWheelUp, Action: MousePress}, "\x1b[<64;6;3M"},
		{"wheel down", MouseEvent{X: 5, Y: 2, Button: MouseWheelDown, Action: MousePress}, "\x1b[<65;6;3M"},
		{"drag", MouseEvent{X: 1, Y: 1, Button: MouseLeft, Action: MouseMotion}, "\x1b[<32;2;2M"},
		{"bare motion", MouseEvent{X: 1, Y: 1, Button: MouseNone, Action: MouseMotion}, "\x1b[<35;2;2M"},
		{"shift alt left", MouseEvent{X: 0, Y: 0, Button: MouseLeft, Action: MousePress, Mods: Shift | Alt}, "\x1b[<12;1;1M"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := string(EncodeMouse(tc.ev, modes)); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEncodeMouseLegacy(t *testing.T) {
	modes := vt.Modes{MouseMode: vt.MouseVT200, MouseEncoding: vt.MouseEncodingX10}
	if got, want := string(EncodeMouse(MouseEvent{X: 0, Y: 0, Button: MouseLeft, Action: MousePress}, modes)), "\x1b[M !!"; got != want {
		t.Fatalf("press = %q, want %q", got, want)
	}
	if got, want := string(EncodeMouse(MouseEvent{X: 0, Y: 0, Button: MouseLeft, Action: MouseRelease}, modes)), "\x1b[M#!!"; got != want {
		t.Fatalf("release = %q, want %q", got, want)
	}
}

func TestEncodeMouseURXVT(t *testing.T) {
	modes := vt.Modes{MouseMode: vt.MouseVT200, MouseEncoding: vt.MouseEncodingURXVT}
	if got, want := string(EncodeMouse(MouseEvent{X: 0, Y: 0, Button: MouseLeft, Action: MousePress}, modes)), "\x1b[32;1;1M"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestEncodeMouseUTF8Coordinates(t *testing.T) {
	modes := vt.Modes{MouseMode: vt.MouseVT200, MouseEncoding: vt.MouseEncodingUTF8}
	got := EncodeMouse(MouseEvent{X: 300, Y: 0, Button: MouseLeft, Action: MousePress}, modes)
	want := []byte{0x1b, '[', 'M', 32}
	want = utf8.AppendRune(want, rune(300+1+32))
	want = utf8.AppendRune(want, rune(0+1+32))
	if string(got) != string(want) {
		t.Fatalf("got %x, want %x", got, want)
	}
}

func TestEncodeMouseModeFiltering(t *testing.T) {
	motion := MouseEvent{X: 1, Y: 1, Button: MouseNone, Action: MouseMotion}
	drag := MouseEvent{X: 1, Y: 1, Button: MouseLeft, Action: MouseMotion}
	release := MouseEvent{X: 1, Y: 1, Button: MouseLeft, Action: MouseRelease}
	press := MouseEvent{X: 1, Y: 1, Button: MouseLeft, Action: MousePress}

	if got := EncodeMouse(press, vt.Modes{MouseMode: vt.MouseOff}); got != nil {
		t.Fatalf("mouse off returned %q", got)
	}
	if got := EncodeMouse(release, vt.Modes{MouseMode: vt.MouseX10}); got != nil {
		t.Fatalf("X10 release returned %q", got)
	}
	if got := EncodeMouse(motion, vt.Modes{MouseMode: vt.MouseVT200}); got != nil {
		t.Fatalf("VT200 motion returned %q", got)
	}
	if got := EncodeMouse(motion, vt.Modes{MouseMode: vt.MouseButtonEvent}); got != nil {
		t.Fatalf("button-event bare motion returned %q", got)
	}
	if got := EncodeMouse(drag, vt.Modes{MouseMode: vt.MouseButtonEvent}); len(got) == 0 {
		t.Fatal("button-event drag was dropped")
	}
	if got := EncodeMouse(motion, vt.Modes{MouseMode: vt.MouseAnyEvent}); len(got) == 0 {
		t.Fatal("any-event motion was dropped")
	}
}

func TestEncodeMouseX10ClampsFarCoordinates(t *testing.T) {
	// The legacy byte protocol cannot express coordinates above 223; xterm
	// clamps instead of dropping the report entirely.
	modes := vt.Modes{MouseMode: vt.MouseVT200, MouseEncoding: vt.MouseEncodingX10}
	got := string(EncodeMouse(MouseEvent{X: 400, Y: 260, Button: MouseLeft, Action: MousePress}, modes))
	if want := "\x1b[M \xff\xff"; got != want { // both axes clamped to 223 (+32 = 255)
		t.Fatalf("clamped press = %q, want %q", got, want)
	}
}
