package vt

import (
	"bytes"
	"runtime"
	"strings"
	"testing"
)

func sixelPixel(ev *ImageEvent, x, y int) [4]byte {
	i := (y*ev.Width + x) * 4
	return [4]byte{ev.Data[i], ev.Data[i+1], ev.Data[i+2], ev.Data[i+3]}
}

// TestProtocol_DCSSixel builds a small image from a palette definition, a
// repeat and a newline, and checks the emitted RGBA placement.
func TestProtocol_DCSSixel(t *testing.T) {
	tm := newTerm(20, 10)
	tm.s.SetCellSize(8, 16)

	// Raster 4x12, register 1 red, four full columns, then two top-row
	// pixels on the next band.
	tm.write("\x1bPq\"1;1;4;12#1;2;100;0;0#1!4~-!2@\x1b\\")

	events := imageEvents(tm.s)
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	ev := events[0]
	if ev.Action != ImagePut || ev.Format != "rgba" {
		t.Fatalf("image = %#v", ev)
	}
	if ev.Width != 4 || ev.Height != 12 || ev.DisplayWidth != 4 || ev.DisplayHeight != 12 {
		t.Fatalf("dimensions = %dx%d display %dx%d", ev.Width, ev.Height, ev.DisplayWidth, ev.DisplayHeight)
	}
	if ev.Cols != 1 || ev.Rows != 1 || ev.Column != 0 || ev.DocumentRow != 0 {
		t.Fatalf("placement = %#v", ev)
	}
	if len(ev.Data) != 4*12*4 {
		t.Fatalf("data length = %d, want %d", len(ev.Data), 4*12*4)
	}
	red := [4]byte{255, 0, 0, 255}
	bg := [4]byte{0x1a, 0x1a, 0x1a, 255}
	for _, p := range [][2]int{{0, 0}, {3, 5}, {0, 6}, {1, 6}} {
		if got := sixelPixel(ev, p[0], p[1]); got != red {
			t.Errorf("pixel %v = %v, want red", p, got)
		}
	}
	for _, p := range [][2]int{{2, 6}, {0, 7}, {3, 11}} {
		if got := sixelPixel(ev, p[0], p[1]); got != bg {
			t.Errorf("pixel %v = %v, want background", p, got)
		}
	}
	if c := tm.s.Cursor(); c.X != 0 || c.Y != 1 {
		t.Fatalf("cursor = %d,%d, want 0,1", c.X, c.Y)
	}
}

func TestSixelRasterAttributes(t *testing.T) {
	tm := newTerm(20, 10)
	tm.s.SetCellSize(8, 16)
	// One painted column but a declared 8x6 raster; padding is background.
	tm.write("\x1bPq\"1;1;8;6#1;2;100;0;0#1~\x1b\\")
	events := imageEvents(tm.s)
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	ev := events[0]
	if ev.Width != 8 || ev.Height != 6 || len(ev.Data) != 8*6*4 {
		t.Fatalf("raster = %dx%d data %d", ev.Width, ev.Height, len(ev.Data))
	}
	if got := sixelPixel(ev, 0, 0); got != [4]byte{255, 0, 0, 255} {
		t.Fatalf("painted pixel = %v", got)
	}
	if got := sixelPixel(ev, 7, 5); got != [4]byte{0x1a, 0x1a, 0x1a, 255} {
		t.Fatalf("padded pixel = %v, want background", got)
	}
}

func TestSixelBackgroundTransparency(t *testing.T) {
	tm := newTerm(20, 10)
	tm.s.SetCellSize(8, 16)

	// P2 = 1: unpainted pixels stay transparent.
	tm.write("\x1bP0;1;0;q\"1;1;2;6#1;2;100;0;0#1~\x1b\\")
	events := imageEvents(tm.s)
	if len(events) != 1 {
		t.Fatalf("transparent events = %d", len(events))
	}
	if got := sixelPixel(events[0], 1, 0); got != [4]byte{0, 0, 0, 0} {
		t.Fatalf("transparent pixel = %v", got)
	}

	// P2 = 0: unpainted pixels take the current background color.
	tm.write("\x1bP0;0;0;q\"1;1;2;6#1;2;100;0;0#1~\x1b\\")
	events = imageEvents(tm.s)
	if len(events) != 1 {
		t.Fatalf("opaque events = %d", len(events))
	}
	if got := sixelPixel(events[0], 1, 0); got != [4]byte{0x1a, 0x1a, 0x1a, 255} {
		t.Fatalf("opaque pixel = %v", got)
	}

	// An SGR background is used for the fill.
	tm.write("\x1b[44m\x1bPq\"1;1;2;6#1;2;100;0;0#1~\x1b\\")
	events = imageEvents(tm.s)
	if len(events) != 1 {
		t.Fatalf("SGR background events = %d", len(events))
	}
	if got := sixelPixel(events[0], 1, 0); got != [4]byte{0, 0, 238, 255} {
		t.Fatalf("SGR background pixel = %v", got)
	}
}

func TestSixelColorModels(t *testing.T) {
	tm := newTerm(20, 10)
	tm.s.SetCellSize(8, 16)

	// HLS: hue 120, lightness 50, saturation 100 is pure green.
	tm.write("\x1bPq\"1;1;1;6#1;1;120;50;100#1~\x1b\\")
	events := imageEvents(tm.s)
	if len(events) != 1 {
		t.Fatalf("HLS events = %d", len(events))
	}
	if got := sixelPixel(events[0], 0, 0); got != [4]byte{0, 255, 0, 255} {
		t.Fatalf("HLS green = %v", got)
	}

	// RGB percentages: 50% is 128.
	tm.write("\x1bPq\"1;1;1;6#1;2;50;0;0#1~\x1b\\")
	events = imageEvents(tm.s)
	if len(events) != 1 {
		t.Fatalf("RGB events = %d", len(events))
	}
	if got := sixelPixel(events[0], 0, 0); got != [4]byte{128, 0, 0, 255} {
		t.Fatalf("50%% red = %v", got)
	}
}

// TestSixelPalettePersists checks that registers survive across sequences and
// reset with RIS/DECSTR.
func TestSixelPalettePersists(t *testing.T) {
	tm := newTerm(20, 10)
	tm.s.SetCellSize(8, 16)

	// Define register 1 red without drawing anything.
	tm.write("\x1bPq#1;2;100;0;0\x1b\\")
	if events := imageEvents(tm.s); len(events) != 0 {
		t.Fatalf("palette-only sequence emitted %#v", events)
	}
	tm.write("\x1bPq\"1;1;1;6#1~\x1b\\")
	events := imageEvents(tm.s)
	if len(events) != 1 {
		t.Fatalf("events = %d", len(events))
	}
	if got := sixelPixel(events[0], 0, 0); got != [4]byte{255, 0, 0, 255} {
		t.Fatalf("persisted register = %v, want red", got)
	}

	// RIS restores the VT340 default, where register 1 is blue.
	tm.write("\x1bc")
	imageEvents(tm.s) // discard the reset's ImageDeleteAll
	tm.write("\x1bPq\"1;1;1;6#1~\x1b\\")
	events = imageEvents(tm.s)
	if len(events) != 1 {
		t.Fatalf("post-RIS events = %d", len(events))
	}
	if got := sixelPixel(events[0], 0, 0); got != [4]byte{51, 51, 204, 255} {
		t.Fatalf("post-RIS register = %v, want default blue", got)
	}

	// DECSTR resets it too.
	tm.write("\x1bPq#1;2;0;100;0\x1b\\")
	tm.write("\x1b[!p")
	tm.write("\x1bPq\"1;1;1;6#1~\x1b\\")
	events = imageEvents(tm.s)
	if len(events) != 1 {
		t.Fatalf("post-DECSTR events = %d", len(events))
	}
	if got := sixelPixel(events[0], 0, 0); got != [4]byte{51, 51, 204, 255} {
		t.Fatalf("post-DECSTR register = %v, want default blue", got)
	}
}

func TestSixelMalformedAndCaps(t *testing.T) {
	for _, seq := range []string{
		"\x1bPq\x1b\\",                // empty
		"\x1bPq#\x1b\\",               // color without a register
		"\x1bPq#1;2;100;0\x1b\\",      // truncated color definition
		"\x1bPq!4\x1b\\",              // repeat without a sixel character
		"\x1bPq\"1;1;4\x1b\\",         // truncated raster attributes
		"\x1bPq\"1;1;99999;10\x1b\\",  // side cap
		"\x1bPq\"1;1;16384;513\x1b\\", // area cap
		"\x1bPq\"1;1;16385;1\x1b\\",   // side cap
		"\x1bPq!1000000~\x1b\\",       // repeat past the width cap
		"\x1bPq#1;2;100;0;x\x1b\\",    // malformed color component
	} {
		tm := newTerm(20, 10)
		tm.write(seq)
		if events := imageEvents(tm.s); len(events) != 0 {
			t.Errorf("%q emitted %#v", seq, events)
		}
		if c := tm.s.Cursor(); c.X != 0 || c.Y != 0 {
			t.Errorf("%q moved the cursor to %d,%d", seq, c.X, c.Y)
		}
	}
}

// TestSixelWorkBound proves a tiny payload of repeated wide runs cannot make
// the decoder do unbounded work; the sequence is discarded without an image.
func TestSixelWorkBound(t *testing.T) {
	tm := newTerm(20, 10)
	var b strings.Builder
	b.WriteString("\x1bPq")
	for i := 0; i < 400; i++ {
		b.WriteString("!16384?$")
	}
	b.WriteString("\x1b\\")
	tm.write(b.String())
	if events := imageEvents(tm.s); len(events) != 0 {
		t.Fatalf("oversized work emitted %d events", len(events))
	}
}

// TestSixelSaturatedQueueSkipsDecode pins the pre-parse budget check: once the
// pending event queue is full, further sixel sequences must be dropped before
// the decoder paints and allocates the canvas (this one is ~33 MiB).
func TestSixelSaturatedQueueSkipsDecode(t *testing.T) {
	tm := newTerm(20, 10)
	tm.s.pendingImageBytes = maxPendingImageBytes
	// 85 bands of 16384 painted columns: a full near-cap canvas with a tiny
	// payload, so only the decode work and its allocation are measurable.
	seq := "\x1bPq" + strings.Repeat("!16384~-", 85) + "\x1b\\"
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for i := 0; i < 20; i++ {
		tm.write(seq)
	}
	runtime.ReadMemStats(&after)
	if events := imageEvents(tm.s); len(events) != 0 {
		t.Fatalf("saturated queue emitted %d events", len(events))
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 32<<20 {
		t.Fatalf("saturated queue decoded %d bytes of image data", alloc)
	}
}

func TestSixelCursorAdvancesAndScrolls(t *testing.T) {
	tm := newTerm(10, 2)
	tm.s.SetCellSize(8, 16)
	// One column, 40 pixels tall: three rows, past the bottom of a 2-row screen.
	tm.write("\x1bPq\"1;1;1;40#1;2;100;0;0#1~\x1b\\")
	events := imageEvents(tm.s)
	if len(events) != 1 {
		t.Fatalf("events = %d", len(events))
	}
	ev := events[0]
	if ev.Rows != 3 || ev.DocumentRow != 0 {
		t.Fatalf("placement = %#v", ev)
	}
	if c := tm.s.Cursor(); c.X != 0 || c.Y != 1 {
		t.Fatalf("cursor = %d,%d, want 0,1", c.X, c.Y)
	}
	if got := tm.s.ScrollbackLen(); got != 2 {
		t.Fatalf("scrollback = %d, want 2", got)
	}
}

// TestSixelPayloadCap checks that an oversized DCS string is dropped by the
// tokenizer without producing an image or a panic.
func TestSixelPayloadCap(t *testing.T) {
	tm := newTerm(20, 10)
	payload := bytes.Repeat([]byte("~"), sixelMaxDataBytes+1)
	tm.writeBytes([]byte("\x1bPq" + string(payload) + "\x1b\\"))
	if events := imageEvents(tm.s); len(events) != 0 {
		t.Fatalf("oversized DCS emitted %d events", len(events))
	}
}
