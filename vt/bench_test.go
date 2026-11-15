package vt_test

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"testing"

	"github.com/kiltum/term/internal/input"
	"github.com/kiltum/term/internal/render"
	"github.com/kiltum/term/internal/search"
	"github.com/kiltum/term/vt"
)

// benchmarkParser measures the receive path only. Events and damage are
// drained every iteration so a long run cannot accumulate per-write state and
// distort the parser numbers.
func benchmarkParser(b *testing.B, input []byte) {
	b.Helper()
	s := vt.New(120, 40)
	s.SetScrollback(0)
	s.Write([]byte("\x1b[?7l")) // disable wrap so the benchmark does not scroll
	s.DrainEvents()
	s.TakeDamage()
	b.SetBytes(int64(len(input)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.Write(input)
		s.DrainEvents()
		s.TakeDamage()
	}
}

func BenchmarkParserASCII(b *testing.B) {
	input := bytes.Repeat([]byte("the quick brown fox jumps over the lazy dog 0123456789 "), 1024)
	benchmarkParser(b, input)
}

func BenchmarkParserSGR(b *testing.B) {
	input := bytes.Repeat([]byte("\x1b[1;38;5;196mX\x1b[0m"), 4096)
	benchmarkParser(b, input)
}

func BenchmarkParserOSC(b *testing.B) {
	input := bytes.Repeat([]byte("\x1b]4;1;rgb:00/ff/00\x07"), 4096)
	benchmarkParser(b, input)
}

func BenchmarkParserUTF8(b *testing.B) {
	input := bytes.Repeat([]byte("日本語テキスト é 👨‍👩‍👧 "), 1024)
	benchmarkParser(b, input)
}

func BenchmarkParserControlHeavy(b *testing.B) {
	input := bytes.Repeat([]byte("\x1b[2J\x1b[Habc\r\n\x1b[K\x1b[1;1H"), 4096)
	benchmarkParser(b, input)
}

// BenchmarkInputEncode measures PTY-side key encoding for legacy keys,
// modifyOtherKeys and the kitty keyboard protocol. Grouped names are stable
// for benchstat.
func BenchmarkInputEncode(b *testing.B) {
	cases := []struct {
		name    string
		ev      input.Event
		modes   vt.Modes
		encode  func(input.Event, vt.Modes) []byte
		payload []byte
	}{
		{
			name:    "legacy/modified-arrow",
			ev:      input.Event{Key: input.KeyUp, Mods: input.Ctrl},
			encode:  input.EncodeEvent,
			payload: []byte("\x1b[1;5A"),
		},
		{
			name:    "legacy/control-letter",
			ev:      input.Event{Key: input.KeyRune, Rune: 'a', Mods: input.Ctrl},
			encode:  input.EncodeEvent,
			payload: []byte("\x01"),
		},
		{
			name:    "modifyOtherKeys/ctrl-shift-a",
			ev:      input.Event{Key: input.KeyRune, Rune: 'A', Mods: input.Ctrl | input.Shift},
			modes:   vt.Modes{ModifyOtherKeys: 2},
			encode:  input.EncodeEvent,
			payload: []byte("\x1b[27;6;65~"),
		},
		{
			name:    "kitty/disambiguate",
			ev:      input.Event{Key: input.KeyEscape},
			modes:   vt.Modes{KittyKeyboardFlags: input.KittyDisambiguate},
			encode:  input.EncodeEvent,
			payload: []byte("\x1b[27u"),
		},
		{
			name:    "kitty/release",
			ev:      input.Event{Key: input.KeyRune, Rune: 'a', Mods: input.Ctrl, Type: input.Release},
			modes:   vt.Modes{KittyKeyboardFlags: input.KittyDisambiguate | input.KittyReportEventTypes},
			encode:  input.EncodeEvent,
			payload: []byte("\x1b[97;5:3u"),
		},
		{
			name:    "paste/bracketed",
			encode:  func(input.Event, vt.Modes) []byte { return input.EncodePaste("hello", true) },
			payload: []byte("\x1b[200~hello\x1b[201~"),
		},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			var out []byte
			for i := 0; i < b.N; i++ {
				out = tc.encode(tc.ev, tc.modes)
			}
			if !bytes.Equal(out, tc.payload) {
				b.Fatalf("encoded %q, want %q", out, tc.payload)
			}
		})
	}
}

// BenchmarkReflow measures a full-width paragraph rewrapping in both
// directions, including the scrollback split.
func BenchmarkReflow(b *testing.B) {
	s := vt.New(120, 40)
	s.SetScrollback(2000)
	for i := 0; i < 200; i++ {
		s.Write([]byte("the quick brown fox jumps over the lazy dog 0123456789 \r\n"))
	}
	s.DrainEvents()
	s.TakeDamage()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.Resize(80, 40)
		s.Resize(120, 40)
	}
}

// BenchmarkSearchScrollback measures internal/search over a realistic
// document with a mix of scrollback and live rows. It uses the same absolute
// row coordinates as the UI.
func BenchmarkSearchScrollback(b *testing.B) {
	s := vt.New(80, 24)
	s.SetScrollback(4000)
	for i := 0; i < 2000; i++ {
		if i%50 == 0 {
			s.Write([]byte("line with a needle in it\r\n"))
		} else {
			s.Write([]byte("ordinary output line without the marker\r\n"))
		}
	}
	s.DrainEvents()
	s.TakeDamage()
	src := search.Source{
		Line: func(row int) []vt.Cell {
			if row < s.ScrollbackLen() {
				return s.ScrollbackRow(row)
			}
			return s.Row(row - s.ScrollbackLen())
		},
		CellText: s.CellText,
		Wrapped: func(row int) bool {
			if row < s.ScrollbackLen() {
				return s.ScrollbackWrapped(row)
			}
			return s.RowWrapped(row - s.ScrollbackLen())
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if matches := search.Find(src, "needle", search.Options{}); len(matches) == 0 {
			b.Fatal("benchmark document lost its matches")
		}
	}
}

// BenchmarkImageProtocol measures the core's iTerm2 OSC 1337 path: base64
// decode, header sizing, placement and cursor advance. The UI decodes pixels;
// this is the cost paid by one goroutine calling Screen.Write.
func BenchmarkImageProtocol(b *testing.B) {
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		b.Fatal(err)
	}
	payload := base64.StdEncoding.EncodeToString(encoded.Bytes())
	seq := []byte("\x1b]1337;File=inline=1:" + payload + "\x07")
	b.SetBytes(int64(len(seq)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s := vt.New(80, 24)
		s.SetScrollback(100)
		s.Write(seq)
		s.DrainEvents()
	}
}

// BenchmarkImageCompositing measures the renderer scaling and compositing one
// decoded RGBA placement into a full frame.
func BenchmarkImageCompositing(b *testing.B) {
	s := vt.New(120, 40)
	for i := 0; i < 40; i++ {
		s.Write([]byte("background text 0123456789\r\n"))
	}
	s.DrainEvents()
	s.TakeDamage()

	r, err := render.New(28)
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	cw, ch := r.CellSize()
	r.Resize(120*cw, 40*ch)

	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for i := range img.Pix {
		img.Pix[i] = uint8(i)
	}
	view := render.View{
		CursorOn: true,
		Images: []render.Image{{
			ID:     1,
			Row:    2,
			Col:    4,
			Cols:   8,
			Rows:   4,
			Width:  64,
			Height: 64,
			Src:    img,
		}},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.Draw(s, vt.Damage{Full: true}, view)
	}
}
