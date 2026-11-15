package vt

import "testing"

// TestConformance runs protocol scripts against the headless core and compares
// a deterministic dump. Regenerate goldens with:
//
//	go test ./vt -run TestConformance -update
func TestConformance(t *testing.T) {
	cases := []struct {
		name   string
		script string
	}{
		{"text", "hello\r\nworld"},
		{"cursor_edit", "abcde\x1b[1;2HX\x1b[K"},
		{"wrap_wide", "界界界"},
		{"sgr", "\x1b[1;31mred\x1b[0m plain"},
		{"osc_title", "\x1b]2;conformance\x07X"},
		{"scroll_region", "\x1b[2;4r\x1b[2;1Ha\x1b[4;1Hb\nc"},
		{"alt_screen", "primary\x1b[?1049h\x1b[Halt\x1b[?1049l"},
		{"charset", "\x1b(0lqqk\x1b(B"},
		{"hyperlink", "\x1b]8;;https://example.com\x07link\x1b]8;;\x07"},
		{"shell_integration", "\x1b]133;A\x07$ \x1b]133;B\x07ls\x1b]133;C\x07\nout\x1b]133;D;0\x07"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tm := newTerm(12, 5)
			tm.write(tc.script)
			checkGolden(t, "conformance/"+tc.name, tm.dump())
		})
	}
}
