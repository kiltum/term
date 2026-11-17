package protocol

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/kiltum/term/vt"
)

func mustEncodeCell(t *testing.T, c vt.Cell) []byte {
	t.Helper()
	enc := &encBuf{}
	if err := enc.terminalCell(c); err != nil {
		t.Fatalf("terminalCell(%+v): %v", c, err)
	}
	return enc.b
}

func decodeCell(t *testing.T, payload []byte) vt.Cell {
	t.Helper()
	dec := newDecBuf(payload)
	got := dec.readTerminalCell()
	if dec.err != nil {
		t.Fatalf("readTerminalCell: %v", dec.err)
	}
	if err := dec.finish(); err != nil {
		t.Fatalf("finish: %v", err)
	}
	return got
}

func TestCellRoundTrip(t *testing.T) {
	//nolint:prealloc // fixed, readable test table
	cases := []struct {
		name string
		cell vt.Cell
	}{
		{"ascii", vt.Cell{Rune: 'A', Width: 1}},
		{"blank", vt.Cell{Rune: 0, Width: 1}},
		{"continuation", vt.Cell{Rune: 0, Width: 0}},
		{"wide", vt.Cell{Rune: '界', Width: 2}},
		{"indexed", vt.Cell{
			Rune: 'i', Width: 1,
			FG: vt.IndexedColor(1), BG: vt.IndexedColor(200), UL: vt.IndexedColor(15),
		}},
		{"rgb", vt.Cell{
			Rune: 'r', Width: 1,
			FG: vt.RGBColor(1, 2, 3), BG: vt.RGBColor(4, 5, 6), UL: vt.RGBColor(7, 8, 9),
		}},
		{"all attrs", vt.Cell{Rune: 'a', Width: 1, Attr: ^vt.Attr(0)}},
		{"cluster", vt.Cell{Rune: 'e', Width: 1, Cluster: 42}},
		{"link", vt.Cell{Rune: 'l', Width: 1, Link: 7}},
		{"image placeholder", vt.Cell{
			Image: 9, Placement: 4, ImageRow: 2, ImageCol: 3,
		}},
	}
	for _, style := range []vt.UnderlineStyle{
		vt.UnderlineNone, vt.UnderlineSingle, vt.UnderlineDouble,
		vt.UnderlineCurly, vt.UnderlineDotted, vt.UnderlineDashed,
	} {
		cases = append(cases, struct {
			name string
			cell vt.Cell
		}{"underline " + string(rune('0'+style)), vt.Cell{Rune: 'u', Width: 1, Underline: style}})
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := decodeCell(t, mustEncodeCell(t, test.cell))
			if !reflect.DeepEqual(got, test.cell) {
				t.Fatalf("cell = %+v, want %+v", got, test.cell)
			}
		})
	}
}

func TestCellEncodeRejectsInvalidValues(t *testing.T) {
	tests := []struct {
		name string
		cell vt.Cell
	}{
		{"width", vt.Cell{Rune: 'a', Width: 3}},
		{"underline", vt.Cell{Rune: 'a', Width: 1, Underline: vt.UnderlineDashed + 1}},
		{"negative rune", vt.Cell{Rune: -1, Width: 1}},
		{"rune past max", vt.Cell{Rune: 0x110000, Width: 1}},
		{"color mode", vt.Cell{Rune: 'a', Width: 1, FG: vt.Color{Mode: vt.ColorMode(9)}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			enc := &encBuf{}
			if err := enc.terminalCell(test.cell); !errors.Is(err, ErrInvalidPayload) {
				t.Fatalf("error = %v, want ErrInvalidPayload", err)
			}
		})
	}
}

func TestCellDecodeRejectsInvalidValues(t *testing.T) {
	valid := mustEncodeCell(t, vt.Cell{Rune: 'a', Width: 1})
	tests := []struct {
		name  string
		index int
		value byte
	}{
		{"width", 4, 3},
		{"underline", 7, 6},
		{"foreground mode", 8, 9},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			payload := append([]byte(nil), valid...)
			payload[test.index] = test.value
			dec := newDecBuf(payload)
			_ = dec.readTerminalCell()
			if !errors.Is(dec.err, ErrInvalidPayload) {
				t.Fatalf("error = %v, want ErrInvalidPayload", dec.err)
			}
		})
	}

	payload := append([]byte(nil), valid...)
	payload[0], payload[1], payload[2], payload[3] = 0xff, 0xff, 0xff, 0xff
	dec := newDecBuf(payload)
	_ = dec.readTerminalCell()
	if !errors.Is(dec.err, ErrInvalidPayload) {
		t.Fatalf("rune error = %v, want ErrInvalidPayload", dec.err)
	}
}

func TestColorRoundTrip(t *testing.T) {
	colors := []vt.Color{
		vt.DefaultColor(),
		vt.IndexedColor(0),
		vt.IndexedColor(255),
		vt.RGBColor(1, 2, 3),
		vt.RGBColor(255, 254, 253),
	}
	for _, want := range colors {
		enc := &encBuf{}
		if err := enc.color(want); err != nil {
			t.Fatalf("color(%+v): %v", want, err)
		}
		dec := newDecBuf(enc.b)
		got := dec.color()
		if err := dec.finish(); err != nil {
			t.Fatalf("finish: %v", err)
		}
		if got != want {
			t.Fatalf("color = %+v, want %+v", got, want)
		}
	}

	dec := newDecBuf([]byte{9})
	_ = dec.color()
	if !errors.Is(dec.err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", dec.err)
	}
}

func TestClusterTableRoundTrip(t *testing.T) {
	want := map[uint32]string{
		1: "é",
		2: "👨‍👩‍👧‍👦",
		9: "🇺🇦",
	}
	enc := &encBuf{}
	if err := enc.clusters(want); err != nil {
		t.Fatalf("clusters: %v", err)
	}
	dec := newDecBuf(enc.b)
	got := dec.clusters()
	if dec.err != nil {
		t.Fatalf("read clusters: %v", dec.err)
	}
	if err := dec.finish(); err != nil {
		t.Fatalf("finish: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("clusters = %+v, want %+v", got, want)
	}

	empty := &encBuf{}
	empty.u16(0)
	dec = newDecBuf(empty.b)
	if got := dec.clusters(); got != nil {
		t.Fatalf("empty cluster table = %+v, want nil", got)
	}
}

func TestClusterTableRejectsInvalid(t *testing.T) {
	t.Run("encode zero id", func(t *testing.T) {
		if err := (&encBuf{}).clusters(map[uint32]string{0: "x"}); !errors.Is(err, ErrInvalidPayload) {
			t.Fatalf("error = %v, want ErrInvalidPayload", err)
		}
	})
	t.Run("encode oversize string", func(t *testing.T) {
		long := strings.Repeat("a", MaxClusterStringLen+1)
		if err := (&encBuf{}).clusters(map[uint32]string{1: long}); !errors.Is(err, ErrInvalidPayload) {
			t.Fatalf("error = %v, want ErrInvalidPayload", err)
		}
	})
	t.Run("decode count cap", func(t *testing.T) {
		enc := &encBuf{}
		enc.u16(MaxClusters + 1)
		dec := newDecBuf(enc.b)
		if got := dec.clusters(); got != nil {
			t.Fatal("decoded clusters past the cap")
		}
		if !errors.Is(dec.err, ErrInvalidPayload) {
			t.Fatalf("error = %v, want ErrInvalidPayload", dec.err)
		}
	})
	t.Run("decode duplicate id", func(t *testing.T) {
		enc := &encBuf{}
		enc.u16(2)
		enc.u32(1)
		_ = enc.str("a")
		enc.u32(1)
		_ = enc.str("b")
		dec := newDecBuf(enc.b)
		dec.clusters()
		if !errors.Is(dec.err, ErrInvalidPayload) {
			t.Fatalf("error = %v, want ErrInvalidPayload", dec.err)
		}
	})
	t.Run("decode zero id", func(t *testing.T) {
		enc := &encBuf{}
		enc.u16(1)
		enc.u32(0)
		_ = enc.str("a")
		dec := newDecBuf(enc.b)
		dec.clusters()
		if !errors.Is(dec.err, ErrInvalidPayload) {
			t.Fatalf("error = %v, want ErrInvalidPayload", dec.err)
		}
	})
	t.Run("decode count exceeds bytes", func(t *testing.T) {
		enc := &encBuf{}
		enc.u16(100)
		dec := newDecBuf(enc.b)
		dec.clusters()
		if !errors.Is(dec.err, ErrInvalidPayload) {
			t.Fatalf("error = %v, want ErrInvalidPayload", dec.err)
		}
	})
}

func TestLinkTableRoundTrip(t *testing.T) {
	want := map[uint32]vt.Hyperlink{
		1: {Params: "id=1", URI: "https://example.com"},
		2: {URI: "mailto:someone@example.com"},
	}
	enc := &encBuf{}
	if err := enc.links(want); err != nil {
		t.Fatalf("links: %v", err)
	}
	dec := newDecBuf(enc.b)
	got := dec.links()
	if dec.err != nil {
		t.Fatalf("read links: %v", dec.err)
	}
	if err := dec.finish(); err != nil {
		t.Fatalf("finish: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("links = %+v, want %+v", got, want)
	}
}

func TestLinkTableRejectsInvalid(t *testing.T) {
	t.Run("encode zero id", func(t *testing.T) {
		if err := (&encBuf{}).links(map[uint32]vt.Hyperlink{0: {URI: "https://example.com"}}); !errors.Is(err, ErrInvalidPayload) {
			t.Fatalf("error = %v, want ErrInvalidPayload", err)
		}
	})
	t.Run("encode oversize uri", func(t *testing.T) {
		link := vt.Hyperlink{URI: "https://" + strings.Repeat("a", MaxLinkURILen)}
		if err := (&encBuf{}).links(map[uint32]vt.Hyperlink{1: link}); !errors.Is(err, ErrInvalidPayload) {
			t.Fatalf("error = %v, want ErrInvalidPayload", err)
		}
	})
	t.Run("decode count cap", func(t *testing.T) {
		enc := &encBuf{}
		enc.u16(MaxLinks + 1)
		dec := newDecBuf(enc.b)
		dec.links()
		if !errors.Is(dec.err, ErrInvalidPayload) {
			t.Fatalf("error = %v, want ErrInvalidPayload", dec.err)
		}
	})
	t.Run("decode duplicate id", func(t *testing.T) {
		enc := &encBuf{}
		enc.u16(2)
		enc.u32(1)
		_ = enc.str("")
		_ = enc.str("https://example.com")
		enc.u32(1)
		_ = enc.str("")
		_ = enc.str("https://example.com")
		dec := newDecBuf(enc.b)
		dec.links()
		if !errors.Is(dec.err, ErrInvalidPayload) {
			t.Fatalf("error = %v, want ErrInvalidPayload", dec.err)
		}
	})
}

func sampleModes() vt.Modes {
	return vt.Modes{
		ApplicationCursor:  true,
		ApplicationKeypad:  false,
		ReverseVideo:       true,
		Origin:             true,
		AutoWrap:           true,
		Autorepeat:         true,
		CursorVisible:      true,
		CursorBlink:        false,
		Insert:             true,
		NewLineMode:        false,
		AlternateScreen:    true,
		BracketedPaste:     true,
		FocusEvents:        true,
		SynchronizedOutput: false,
		GraphemeClustering: true,
		LeftRightMargin:    true,
		MetaSendsEscape:    true,
		AltSendsEscape:     false,
		ReverseWrap:        true,
		MoreFix:            true,
		MouseMode:          vt.MouseButtonEvent,
		MouseEncoding:      vt.MouseEncodingSGR,
		ModifyOtherKeys:    2,
		KittyKeyboardFlags: 1 | 4 | 16,
	}
}

func TestModesRoundTrip(t *testing.T) {
	for _, want := range []vt.Modes{sampleModes(), {}} {
		enc := &encBuf{}
		if err := enc.modes(want); err != nil {
			t.Fatalf("modes: %v", err)
		}
		dec := newDecBuf(enc.b)
		got := dec.modes()
		if dec.err != nil {
			t.Fatalf("read modes: %v", dec.err)
		}
		if err := dec.finish(); err != nil {
			t.Fatalf("finish: %v", err)
		}
		if got != want {
			t.Fatalf("modes = %+v, want %+v", got, want)
		}
	}
}

func TestModesRejectsUnknownAndOutOfRange(t *testing.T) {
	t.Run("unknown bitmap bit", func(t *testing.T) {
		enc := &encBuf{}
		enc.u32(1 << 20)
		enc.u8(0)
		enc.u8(0)
		enc.u8(0)
		enc.u32(0)
		dec := newDecBuf(enc.b)
		dec.modes()
		if !errors.Is(dec.err, ErrInvalidPayload) {
			t.Fatalf("error = %v, want ErrInvalidPayload", dec.err)
		}
	})
	t.Run("mouse mode", func(t *testing.T) {
		enc := &encBuf{}
		enc.u32(0)
		enc.u8(uint8(vt.MouseAnyEvent) + 1)
		enc.u8(0)
		enc.u8(0)
		enc.u32(0)
		dec := newDecBuf(enc.b)
		dec.modes()
		if !errors.Is(dec.err, ErrInvalidPayload) {
			t.Fatalf("error = %v, want ErrInvalidPayload", dec.err)
		}
	})
	t.Run("kitty flags", func(t *testing.T) {
		enc := &encBuf{}
		enc.u32(0)
		enc.u8(0)
		enc.u8(0)
		enc.u8(0)
		enc.u32(maxKittyKeyboardFlags + 1)
		dec := newDecBuf(enc.b)
		dec.modes()
		if !errors.Is(dec.err, ErrInvalidPayload) {
			t.Fatalf("error = %v, want ErrInvalidPayload", dec.err)
		}
	})
}

func sampleColorOverrides() vt.ColorOverrides {
	var c vt.ColorOverrides
	c.FG = vt.RGBColor(1, 2, 3)
	c.HasFG = true
	c.HasBG = false
	c.Cursor = vt.RGBColor(4, 5, 6)
	c.HasCursor = true
	c.Palette[1] = vt.RGBColor(10, 20, 30)
	c.PaletteSet[1] = true
	c.Palette[255] = vt.RGBColor(40, 50, 60)
	c.PaletteSet[255] = true
	return c
}

func TestColorOverridesUnsetVersusSet(t *testing.T) {
	want := sampleColorOverrides()
	enc := &encBuf{}
	if err := enc.colorOverrides(want); err != nil {
		t.Fatalf("colorOverrides: %v", err)
	}
	dec := newDecBuf(enc.b)
	got := dec.colorOverrides()
	if dec.err != nil {
		t.Fatalf("read color overrides: %v", dec.err)
	}
	if err := dec.finish(); err != nil {
		t.Fatalf("finish: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("colors = %+v, want %+v", got, want)
	}
	if got.HasBG {
		t.Fatal("unset background decoded as set")
	}
	if got.PaletteSet[0] {
		t.Fatal("unset palette entry decoded as set")
	}

	// Only explicitly set palette entries may carry a color on the wire.
	setCount := 0
	for _, set := range want.PaletteSet {
		if set {
			setCount++
		}
	}
	if setCount != 2 {
		t.Fatalf("sample palette set count = %d, want 2", setCount)
	}
}

func TestColorOverridesDropsUnsetValues(t *testing.T) {
	var want vt.ColorOverrides
	// These values are not application-set, so they must not appear on the
	// wire even when the source carries a concrete color.
	want.FG = vt.RGBColor(1, 2, 3)
	want.BG = vt.IndexedColor(9)
	want.Cursor = vt.RGBColor(4, 5, 6)
	enc := &encBuf{}
	if err := enc.colorOverrides(want); err != nil {
		t.Fatalf("colorOverrides: %v", err)
	}
	dec := newDecBuf(enc.b)
	got := dec.colorOverrides()
	if dec.err != nil {
		t.Fatalf("read color overrides: %v", dec.err)
	}
	if got.HasFG || got.HasBG || got.HasCursor {
		t.Fatalf("unset fields decoded as set: %+v", got)
	}
	if got.FG != (vt.Color{}) || got.BG != (vt.Color{}) || got.Cursor != (vt.Color{}) {
		t.Fatalf("unset fields carried values: %+v", got)
	}
}

func TestColorOverridesRejectsNonRGBPalette(t *testing.T) {
	var c vt.ColorOverrides
	c.Palette[3] = vt.IndexedColor(3)
	c.PaletteSet[3] = true
	if err := (&encBuf{}).colorOverrides(c); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", err)
	}
}

func TestCursorOverridesUnsetVersusSet(t *testing.T) {
	cases := []vt.CursorOverrides{
		{},
		{Style: vt.CursorBlock, Blink: false},
		{Style: vt.CursorBar, HasStyle: true, Blink: true, HasBlink: true},
		{Style: vt.CursorUnderline, HasStyle: true, Blink: false, HasBlink: true},
	}
	for _, want := range cases {
		enc := &encBuf{}
		if err := enc.cursorOverrides(want); err != nil {
			t.Fatalf("cursorOverrides: %v", err)
		}
		dec := newDecBuf(enc.b)
		got := dec.cursorOverrides()
		if dec.err != nil {
			t.Fatalf("read cursor overrides: %v", dec.err)
		}
		if got != want {
			t.Fatalf("cursor overrides = %+v, want %+v", got, want)
		}
	}
}

func TestCursorOverridesDropsUnsetValues(t *testing.T) {
	want := vt.CursorOverrides{Style: vt.CursorBar, Blink: true}
	enc := &encBuf{}
	if err := enc.cursorOverrides(want); err != nil {
		t.Fatalf("cursorOverrides: %v", err)
	}
	dec := newDecBuf(enc.b)
	got := dec.cursorOverrides()
	if dec.err != nil {
		t.Fatalf("read cursor overrides: %v", dec.err)
	}
	if got.HasStyle || got.HasBlink {
		t.Fatalf("unset cursor fields decoded as set: %+v", got)
	}
	if got.Style != vt.CursorBlock || got.Blink {
		t.Fatalf("unset cursor fields carried values: %+v", got)
	}
}

func samplePaneState(cols, rows uint16) PaneState {
	return PaneState{
		Cols:       cols,
		Rows:       rows,
		Scrollback: 12,
		CellPx:     CellSize{W: 9, H: 18},
		Cursor: vt.Cursor{
			X: 1, Y: 2, Visible: true, Style: vt.CursorBar, Blink: true,
		},
		CursorOverrides: vt.CursorOverrides{
			Style: vt.CursorUnderline, HasStyle: true, Blink: false, HasBlink: true,
		},
		Modes:   sampleModes(),
		Colors:  sampleColorOverrides(),
		Reverse: true,
		Title:   "example — title",
		CWD:     "/tmp/work",
	}
}

func TestPaneStateRoundTrip(t *testing.T) {
	for _, want := range []PaneState{samplePaneState(80, 24), {
		Cols: 1, Rows: 1,
		Cursor: vt.Cursor{Visible: true},
		Modes:  vt.Modes{GraphemeClustering: true},
	}} {
		enc := &encBuf{}
		if err := enc.paneState(&want); err != nil {
			t.Fatalf("paneState: %v", err)
		}
		dec := newDecBuf(enc.b)
		got := dec.paneState()
		if dec.err != nil {
			t.Fatalf("read pane state: %v", dec.err)
		}
		if err := dec.finish(); err != nil {
			t.Fatalf("finish: %v", err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("state = %+v, want %+v", got, want)
		}
	}
}

func TestPaneStateEmptyCWDRoundTripsAsUnset(t *testing.T) {
	want := samplePaneState(1, 1)
	want.CWD = ""
	enc := &encBuf{}
	if err := enc.paneState(&want); err != nil {
		t.Fatalf("paneState: %v", err)
	}
	dec := newDecBuf(enc.b)
	got := dec.paneState()
	if dec.err != nil {
		t.Fatalf("read pane state: %v", dec.err)
	}
	if got.CWD != "" {
		t.Fatalf("CWD = %q, want empty", got.CWD)
	}
}

func sampleSnapshot() PaneSnapshot {
	state := samplePaneState(3, 2)
	state.Scrollback = 5
	return PaneSnapshot{
		Generation:  7,
		FirstDocRow: 5,
		State:       state,
		Clusters:    map[uint32]string{1: "👨‍👩‍👧‍👦"},
		Links:       map[uint32]vt.Hyperlink{1: {Params: "id=1", URI: "https://example.com"}},
		Rows: []CellRow{
			{Index: 0, Wrapped: false, Cells: []vt.Cell{
				{Rune: 'h', Width: 1},
				{Rune: 'i', Width: 1, Cluster: 1},
				{Rune: '!', Width: 1, Link: 1},
			}},
			{Index: 1, Wrapped: true, Cells: []vt.Cell{
				{Rune: 'x', Width: 2, FG: vt.RGBColor(1, 2, 3)},
				{Rune: 0, Width: 0},
				{},
			}},
		},
	}
}

func TestPaneSnapshotRoundTrip(t *testing.T) {
	want := sampleSnapshot()
	enc := &encBuf{}
	if err := enc.paneSnapshot(&want); err != nil {
		t.Fatalf("paneSnapshot: %v", err)
	}
	dec := newDecBuf(enc.b)
	got := dec.paneSnapshot()
	if dec.err != nil {
		t.Fatalf("read snapshot: %v", dec.err)
	}
	if err := dec.finish(); err != nil {
		t.Fatalf("finish: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("snapshot = %+v, want %+v", got, want)
	}
}

func TestPaneSnapshotRequiresCompleteRows(t *testing.T) {
	want := sampleSnapshot()
	want.Rows = want.Rows[:1]
	if err := (&encBuf{}).paneSnapshot(&want); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", err)
	}

	want = sampleSnapshot()
	want.Rows[1].Index = 0
	if err := (&encBuf{}).paneSnapshot(&want); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", err)
	}
}

func TestSnapshotRejectsDanglingReferences(t *testing.T) {
	want := sampleSnapshot()
	enc := &encBuf{}
	if err := enc.paneSnapshot(&want); err != nil {
		t.Fatalf("paneSnapshot: %v", err)
	}
	// Blank out the cluster table count so the referenced ids are absent. Walk
	// a copy to find the offset rather than hard-coding the variable-length
	// state block.
	dec := newDecBuf(enc.b)
	_ = dec.u64()
	_ = dec.u64()
	_ = dec.paneState()
	if dec.err != nil {
		t.Fatalf("state: %v", dec.err)
	}
	clusterOffset := dec.off
	payload := append([]byte(nil), enc.b...)
	// The encoded cluster table starts with a u16 count of 1. Replace it with
	// zero so both referenced ids become dangling.
	payload[clusterOffset] = 0
	payload[clusterOffset+1] = 0
	dec = newDecBuf(payload)
	dec.paneSnapshot()
	if !errors.Is(dec.err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", dec.err)
	}
}

func TestSnapshotDecodeRejectsBadRowCount(t *testing.T) {
	state := samplePaneState(1, 2)
	enc := &encBuf{}
	enc.u64(1)
	enc.u64(0)
	if err := enc.paneState(&state); err != nil {
		t.Fatalf("paneState: %v", err)
	}
	if err := enc.clusters(nil); err != nil {
		t.Fatalf("clusters: %v", err)
	}
	if err := enc.links(nil); err != nil {
		t.Fatalf("links: %v", err)
	}
	enc.u16(1) // the grid declares two rows
	dec := newDecBuf(enc.b)
	dec.paneSnapshot()
	if !errors.Is(dec.err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", dec.err)
	}
}

func TestRowDecodeRejectsOversizeCellCount(t *testing.T) {
	enc := &encBuf{}
	enc.u16(0)
	enc.boolean(false)
	enc.u16(MaxColumnsPerRow + 1)
	dec := newDecBuf(enc.b)
	dec.cellRow()
	if !errors.Is(dec.err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", dec.err)
	}
}

func sampleDamage() PaneDamage {
	return PaneDamage{
		Generation: 3,
		State:      samplePaneState(2, 3),
		Clusters:   map[uint32]string{2: "é"},
		Links:      map[uint32]vt.Hyperlink{2: {URI: "https://example.com/2"}},
		Rows: []CellRow{
			{Index: 2, Wrapped: true, Cells: []vt.Cell{
				{Rune: 'e', Width: 1, Cluster: 2},
				{Rune: 'x', Width: 1, Link: 2},
			}},
		},
	}
}

func TestPaneDamageRoundTrip(t *testing.T) {
	want := sampleDamage()
	enc := &encBuf{}
	if err := enc.paneDamage(&want); err != nil {
		t.Fatalf("paneDamage: %v", err)
	}
	dec := newDecBuf(enc.b)
	got := dec.paneDamage()
	if dec.err != nil {
		t.Fatalf("read damage: %v", dec.err)
	}
	if err := dec.finish(); err != nil {
		t.Fatalf("finish: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("damage = %+v, want %+v", got, want)
	}
}

func TestPaneDamageRejectsBadRows(t *testing.T) {
	want := sampleDamage()
	want.Rows[0].Index = want.State.Rows
	if err := (&encBuf{}).paneDamage(&want); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("out-of-range error = %v, want ErrInvalidPayload", err)
	}

	want = sampleDamage()
	want.Rows = append(want.Rows, want.Rows[0])
	if err := (&encBuf{}).paneDamage(&want); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("duplicate error = %v, want ErrInvalidPayload", err)
	}
}

func TestPaneHistoryRoundTrip(t *testing.T) {
	want := PaneHistory{
		FirstDocRow: 100,
		Clusters:    map[uint32]string{3: "🇺🇦"},
		Links:       map[uint32]vt.Hyperlink{3: {URI: "mailto:a@example.com"}},
		Rows: []CellRow{
			{Index: 0, Wrapped: true, Cells: []vt.Cell{{Rune: 'a', Width: 1, Cluster: 3}}},
			{Index: 1, Wrapped: false, Cells: []vt.Cell{{Rune: 'b', Width: 1, Link: 3}}},
		},
	}
	enc := &encBuf{}
	if err := enc.paneHistory(&want); err != nil {
		t.Fatalf("paneHistory: %v", err)
	}
	dec := newDecBuf(enc.b)
	got := dec.paneHistory()
	if dec.err != nil {
		t.Fatalf("read history: %v", dec.err)
	}
	if err := dec.finish(); err != nil {
		t.Fatalf("finish: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("history = %+v, want %+v", got, want)
	}
}

func TestPaneHistoryRejectsOrderAndCount(t *testing.T) {
	want := PaneHistory{Rows: []CellRow{{Index: 1, Cells: nil}}}
	if err := (&encBuf{}).paneHistory(&want); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("order error = %v, want ErrInvalidPayload", err)
	}

	enc := &encBuf{}
	enc.u64(0)
	if err := enc.clusters(nil); err != nil {
		t.Fatalf("clusters: %v", err)
	}
	if err := enc.links(nil); err != nil {
		t.Fatalf("links: %v", err)
	}
	enc.u16(MaxRowsPerMessage + 1)
	dec := newDecBuf(enc.b)
	dec.paneHistory()
	if !errors.Is(dec.err, ErrInvalidPayload) {
		t.Fatalf("count error = %v, want ErrInvalidPayload", dec.err)
	}
}

func TestSnapshotEncodeRejectsOversizeFrame(t *testing.T) {
	cols := uint16(MaxColumnsPerRow)
	rows := uint16(150)
	state := PaneState{Cols: cols, Rows: rows, Cursor: vt.Cursor{Visible: true}, Modes: vt.Modes{}}
	row := CellRow{Index: 0, Cells: make([]vt.Cell, cols)}
	for i := range row.Cells {
		row.Cells[i] = vt.Cell{Rune: 'a', Width: 1}
	}
	snapshot := PaneSnapshot{State: state, Rows: make([]CellRow, rows)}
	for i := range snapshot.Rows {
		snapshot.Rows[i] = CellRow{Index: uint16(i), Cells: row.Cells}
	}
	enc := &encBuf{}
	if err := enc.paneSnapshot(&snapshot); err != nil {
		t.Fatalf("paneSnapshot: %v", err)
	}
	if _, err := enc.bounded(); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("error = %v, want ErrFrameTooLarge", err)
	}
}
