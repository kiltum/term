package vt

import "testing"

func TestColorOverridesTrackApplicationOnly(t *testing.T) {
	s := New(10, 3)
	if got := s.ColorOverrides(); got.HasFG || got.HasBG || got.HasCursor || got.PaletteSet[1] {
		t.Fatalf("new screen has overrides: %+v", got)
	}

	// Theme/config setup is a baseline, not an application override.
	s.SetPaletteColor(1, RGBColor(1, 2, 3))
	s.SetDefaultColors(RGBColor(4, 5, 6), RGBColor(7, 8, 9), RGBColor(10, 11, 12))
	got := s.ColorOverrides()
	if got.HasFG || got.HasBG || got.HasCursor || got.PaletteSet[1] {
		t.Fatalf("baseline marked as override: %+v", got)
	}

	s.Write([]byte("\x1b]4;1;rgb:11/22/33\x1b\\"))
	s.Write([]byte("\x1b]10;rgb:44/55/66\x1b\\\x1b]11;rgb:77/88/99\x1b\\\x1b]12;rgb:aa/bb/cc\x1b\\"))
	got = s.ColorOverrides()
	if !got.PaletteSet[1] || !got.HasFG || !got.HasBG || !got.HasCursor {
		t.Fatalf("application colors not marked: %+v", got)
	}
	if got.Palette[1] != RGBColor(0x11, 0x22, 0x33) || got.FG != RGBColor(0x44, 0x55, 0x66) {
		t.Fatalf("override values = %+v", got)
	}

	s.Write([]byte("\x1b]104;1\x1b\\\x1b]110\x1b\\\x1b]111\x1b\\\x1b]112\x1b\\"))
	got = s.ColorOverrides()
	if got.PaletteSet[1] || got.HasFG || got.HasBG || got.HasCursor {
		t.Fatalf("resets did not clear overrides: %+v", got)
	}

	s.Write([]byte("\x1b]4;2;rgb:01/02/03\x1b\\\x1b]10;rgb:04/05/06\x1b\\"))
	s.Reset()
	got = s.ColorOverrides()
	if got.PaletteSet[2] || got.HasFG {
		t.Fatalf("RIS did not clear overrides: %+v", got)
	}
}

func TestColorOverridesSurviveSoftReset(t *testing.T) {
	s := New(10, 3)
	s.Write([]byte("\x1b]4;1;rgb:11/22/33\x1b\\\x1b]11;rgb:44/55/66\x1b\\"))
	s.Write([]byte("\x1b[!p")) // DECSTR
	got := s.ColorOverrides()
	if !got.PaletteSet[1] || !got.HasBG {
		t.Fatalf("DECSTR dropped color overrides: %+v", got)
	}
}

func TestCursorOverrides(t *testing.T) {
	s := New(10, 3)
	if got := s.CursorOverrides(); got.HasStyle || got.HasBlink {
		t.Fatalf("new screen has a cursor override: %+v", got)
	}
	s.SetCursorStyle(CursorBar, true)
	if got := s.CursorOverrides(); got.HasStyle || got.HasBlink {
		t.Fatalf("baseline cursor style marked as override: %+v", got)
	}
	s.Write([]byte("\x1b[4 q")) // DECSCUSR underline, steady
	got := s.CursorOverrides()
	if !got.HasStyle || !got.HasBlink || got.Style != CursorUnderline || got.Blink {
		t.Fatalf("override = %+v", got)
	}
	s.Write([]byte("\x1b[0 q")) // default: return to client default
	if got := s.CursorOverrides(); got.HasStyle || got.HasBlink || got.Style != CursorBlock || !got.Blink {
		t.Fatalf("default = %+v", got)
	}
	s.Write([]byte("\x1b[?12h")) // mode 12 is a blink override
	if got := s.CursorOverrides(); !got.HasBlink || !got.Blink || got.HasStyle {
		t.Fatalf("mode 12 override = %+v", got)
	}
	s.Write([]byte("\x1b[3 q"))
	s.Write([]byte("\x1b[!p")) // DECSTR clears the application style
	if got := s.CursorOverrides(); got.HasStyle || got.HasBlink {
		t.Fatalf("DECSTR kept the cursor override: %+v", got)
	}
}

func TestQueryBaselineAnswersUnsetEntries(t *testing.T) {
	s := New(10, 3)
	var pal Palette
	pal[1] = RGBColor(0x01, 0x02, 0x03)
	s.SetQueryBaseline(
		RGBColor(0x11, 0x22, 0x33), RGBColor(0x44, 0x55, 0x66), RGBColor(0x77, 0x88, 0x99),
		pal, CursorBar, true,
	)
	if got := s.ColorOverrides(); got.HasFG || got.HasBG || got.HasCursor || got.PaletteSet[1] {
		t.Fatalf("baseline marked as an application override: %+v", got)
	}
	if got := s.CursorOverrides(); got.HasStyle || got.HasBlink {
		t.Fatalf("baseline cursor marked as an application override: %+v", got)
	}

	reply := string(s.Write([]byte("\x1b]10;?\x07\x1b]11;?\x07\x1b]4;1;?\x07")))
	want := "\x1b]10;rgb:1111/2222/3333\x1b\\" +
		"\x1b]11;rgb:4444/5555/6666\x1b\\" +
		"\x1b]4;1;rgb:0101/0202/0303\x1b\\"
	if reply != want {
		t.Fatalf("replies = %q, want %q", reply, want)
	}

	// An explicit application value wins over a later baseline update.
	s.Write([]byte("\x1b]10;rgb:aa/bb/cc\x07\x1b]4;1;rgb:dd/ee/ff\x07"))
	s.SetQueryBaseline(
		RGBColor(1, 1, 1), RGBColor(2, 2, 2), RGBColor(3, 3, 3),
		Palette{}, CursorBlock, false,
	)
	reply = string(s.Write([]byte("\x1b]10;?\x07\x1b]4;1;?\x07")))
	want = "\x1b]10;rgb:aaaa/bbbb/cccc\x1b\\\x1b]4;1;rgb:dddd/eeee/ffff\x1b\\"
	if reply != want {
		t.Fatalf("override replies = %q, want %q", reply, want)
	}

	// A reset restores the baseline rather than the built-in xterm colours.
	s.Reset()
	reply = string(s.Write([]byte("\x1b]11;?\x07")))
	if want := "\x1b]11;rgb:0202/0202/0202\x1b\\"; reply != want {
		t.Fatalf("RIS reply = %q, want %q", reply, want)
	}
}
