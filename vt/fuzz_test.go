package vt

import (
	"testing"
)

// Fuzz limits keep each iteration cheap and turn resource-bound bugs into
// deterministic failures. They are deliberately generous for a 20x5 screen.
const (
	fuzzCols        = 20
	fuzzRows        = 5
	fuzzPayloadCap  = 64 << 10
	fuzzReplyCap    = 1 << 20
	fuzzEventCap    = 1024
	fuzzScrollback  = 8
	fuzzEventText   = 4096
	fuzzAPCPayload  = 16 << 10
	fuzzImageDataFn = maxImageBytes // alias so the intent is local to the fuzzers
)

func FuzzParser(f *testing.F) {
	seeds := [][]byte{
		[]byte("hello"),
		[]byte("\x1b[1;31mred\x1b[0m"),
		[]byte("\x1b]2;title\x07"),
		[]byte("\x1bP$qm\x1b\\"),
		[]byte("界é👨‍👩‍👧"),
		[]byte("\x1b[?1049h"),
		[]byte("\x1b[38:2::1:2:3mX"),
		{0x1b, 0x5b, 0x39, 0x39, 0x3b, 0x3a, 0x3f, 0xff, 0xfe},
	}
	for _, seed := range seeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 4096 {
			data = data[:4096]
		}

		whole := newTerm(fuzzCols, fuzzRows)
		whole.writeBytes(data)

		chunked := newTerm(fuzzCols, fuzzRows)
		for i := range data {
			chunked.writeBytes(data[i : i+1])
		}

		if got, want := chunked.dump(), whole.dump(); got != want {
			t.Fatalf("chunk-boundary dependence for %q", data)
		}
	})
}

// FuzzOSC drives arbitrary bytes through the OSC dispatcher. It asserts that
// dispatch is bounded: replies, events, clipboard/text payloads and scrollback
// all stay within their documented caps and the screen dimensions never change.
func FuzzOSC(f *testing.F) {
	seeds := [][]byte{
		[]byte("2;title"),
		[]byte("0;icon\x07rest"),
		[]byte("4;1;rgb:00/ff/00"),
		[]byte("4;1;?"),
		[]byte("5;1;#010203"),
		[]byte("8;;https://example.com"),
		[]byte("10;?"),
		[]byte("52;c;aGk="),
		[]byte("52;c;?"),
		[]byte("104;1;2;3"),
		[]byte("105"),
		[]byte("110"),
		[]byte("133;A"),
		[]byte("133;D;7"),
		[]byte("777;notify;Title;Body"),
		[]byte("1337;File=inline=1:AAAA"),
		[]byte("1337;MultipartFile=inline=1"),
		[]byte("50;font"),
		[]byte("22;shape"),
	}
	for _, seed := range seeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > fuzzPayloadCap {
			data = data[:fuzzPayloadCap]
		}
		s := fuzzScreen()
		reply := s.Write(fuzzOSCSequence(data))
		fuzzCheckScreen(t, s, reply)
	})
}

// FuzzDCS drives arbitrary bytes through the DCS dispatcher (DECRQSS and
// XTGETTCAP). Replies are bounded, no string is echoed to the screen, and the
// screen and scrollback stay stable.
func FuzzDCS(f *testing.F) {
	seeds := [][]byte{
		[]byte("$qm"),
		[]byte("$qr"),
		[]byte("$q q"),
		[]byte("$q\"q"),
		[]byte("+q544e"),
		[]byte("+q7a7a"),
		[]byte("+q436F"),
		[]byte("1$r0m"),
		[]byte("$q" + "abcdefgh"),
	}
	for _, seed := range seeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > fuzzPayloadCap {
			data = data[:fuzzPayloadCap]
		}
		s := fuzzScreen()
		reply := s.Write(fuzzStringSequence("\x1bP", data))
		fuzzCheckScreen(t, s, reply)
	})
}

// FuzzAPC drives arbitrary bytes through the APC dispatcher, which carries the
// kitty graphics protocol. Image parsing has its own pixel/byte caps; this
// target checks them along with the generic reply/event/scrollback bounds.
func FuzzAPC(f *testing.F) {
	seeds := [][]byte{
		[]byte("G"),
		[]byte("Gi=1;AAAA"),
		[]byte("Gf=24,s=1,v=1;AAAA"),
		[]byte("Ga=d"),
		[]byte("Ga=q"),
		[]byte("Gf=100,s=1,v=1;AAAA"),
		[]byte("Gf=24,s=1,v=1,o=z;AAAA"),
		[]byte("Gt=f;AAAA"),
		[]byte("unknown"),
	}
	for _, seed := range seeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > fuzzAPCPayload {
			data = data[:fuzzAPCPayload]
		}
		s := fuzzScreen()
		reply := s.Write(fuzzStringSequence("\x1b_", data))
		events := fuzzCheckScreen(t, s, reply)
		if len(s.imagePlacements) > 32 {
			t.Fatalf("image placements = %d, want <= 32", len(s.imagePlacements))
		}
		if s.imageStoreBytes > maxStoredImageBytes {
			t.Fatalf("stored image bytes = %d, want <= %d", s.imageStoreBytes, maxStoredImageBytes)
		}
		for _, ev := range events {
			if ev.Kind != EventImage || ev.Image == nil {
				continue
			}
			if len(ev.Image.Data) > fuzzImageDataFn {
				t.Fatalf("image payload = %d, want <= %d", len(ev.Image.Data), fuzzImageDataFn)
			}
		}
	})
}

// FuzzSixel drives arbitrary bytes through the sixel decoder. The decoder
// builds an RGBA image from untrusted input, so this target checks the shared
// screen bounds plus the image dimension and byte caps.
func FuzzSixel(f *testing.F) {
	seeds := [][]byte{
		[]byte("q"),
		[]byte("q\"1;1;4;12#1;2;100;0;0#1!4~-!2@"),
		[]byte("0;1;0;q\"1;1;2;6#1;1;120;50;100#1~"),
		[]byte("q#1;2;50;0;0!5~$!2?"),
		[]byte("q\"1;1;99999;10"),
		[]byte("q\"1;1;16384;513"),
		[]byte("q!16384?$"),
		[]byte("q#1;2;100;0"),
		[]byte("q\"1;1;1;6#1;1;0;50;100#1~"),
	}
	for _, seed := range seeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > fuzzPayloadCap {
			data = data[:fuzzPayloadCap]
		}
		s := fuzzScreen()
		reply := s.Write(fuzzStringSequence("\x1bP", data))
		events := fuzzCheckScreen(t, s, reply)
		for _, ev := range events {
			if ev.Kind != EventImage || ev.Image == nil || ev.Image.Action != ImagePut {
				continue
			}
			im := ev.Image
			if im.Width <= 0 || im.Height <= 0 ||
				im.Width > maxImageDimension || im.Height > maxImageDimension {
				t.Fatalf("bad sixel dimensions %dx%d", im.Width, im.Height)
			}
			if int64(im.Width)*int64(im.Height) > maxImagePixels {
				t.Fatalf("sixel area = %d", im.Width*im.Height)
			}
			if len(im.Data) != im.Width*im.Height*4 {
				t.Fatalf("sixel data = %d for %dx%d", len(im.Data), im.Width, im.Height)
			}
			if im.Cols < 1 || im.Rows < 1 || im.Cols > maxImageCols || im.Rows > maxImageRows {
				t.Fatalf("sixel cell span = %dx%d", im.Cols, im.Rows)
			}
		}
	})
}

func fuzzScreen() *Screen {
	s := New(fuzzCols, fuzzRows)
	s.SetScrollback(fuzzScrollback)
	return s
}

// fuzzOSCSequence frames data as an OSC payload terminated by BEL. Control
// bytes inside data may terminate or nest sequences early; that only widens
// the states the parser is asked to survive.
func fuzzOSCSequence(data []byte) []byte {
	out := make([]byte, 0, len(data)+3)
	out = append(out, 0x1b, ']')
	out = append(out, data...)
	out = append(out, 0x07)
	return out
}

// fuzzStringSequence frames data between a string introducer and ST.
func fuzzStringSequence(prefix string, data []byte) []byte {
	out := make([]byte, 0, len(prefix)+len(data)+2)
	out = append(out, prefix...)
	out = append(out, data...)
	out = append(out, 0x1b, '\\')
	return out
}

// fuzzCheckScreen enforces the invariants every fuzz target shares and returns
// the drained events for target-specific checks.
func fuzzCheckScreen(t *testing.T, s *Screen, reply []byte) []Event {
	t.Helper()
	if cols, rows := s.Size(); cols != fuzzCols || rows != fuzzRows {
		t.Fatalf("size changed to %dx%d", cols, rows)
	}
	if len(reply) > fuzzReplyCap {
		t.Fatalf("reply grew to %d bytes", len(reply))
	}
	events := s.DrainEvents()
	if len(events) > fuzzEventCap {
		t.Fatalf("event count = %d, want <= %d", len(events), fuzzEventCap)
	}
	for _, ev := range events {
		switch ev.Kind {
		case EventTitle, EventIconTitle, EventNotification:
			// Display text is sanitized and capped at oscMaxTitleRunes.
			if len(ev.Text) > fuzzEventText || len(ev.Title) > fuzzEventText || len(ev.Body) > fuzzEventText {
				t.Fatalf("unbounded display text: %+v", ev)
			}
		case EventCWD:
			// The parser's OSC cap bounds the stored URI.
			if len(ev.Text) > fuzzPayloadCap {
				t.Fatalf("unbounded CWD: %d bytes", len(ev.Text))
			}
		case EventClipboard:
			if len(ev.Data) > oscMaxClipboard {
				t.Fatalf("unbounded clipboard payload: %d bytes", len(ev.Data))
			}
		case EventBell, EventPrompt:
			// No variable-length payload.
		case EventPointerShape, EventFont:
			// Sanitized display strings.
			if len(ev.Text) > fuzzEventText {
				t.Fatalf("unbounded display text: %d bytes", len(ev.Text))
			}
		case EventProgramStatus:
			p := ev.Program
			if p == nil {
				t.Fatal("program status event without payload")
			}
			if len(p.ID) > programMaxID || len(p.App) > programMaxApp ||
				len(p.Title) > programMaxTitleRune*4 || len(p.Msg) > programMaxMsgRunes*4 ||
				len(p.Kind) > 16 {
				t.Fatalf("unbounded program status text: %+v", p)
			}
		case EventImage:
			// Checked below.
		}
		if ev.Image != nil && len(ev.Image.Data) > maxImageBytes {
			t.Fatalf("unbounded image payload: %d bytes", len(ev.Image.Data))
		}
	}
	if n := s.ScrollbackLen(); n > fuzzScrollback {
		t.Fatalf("scrollback grew to %d lines, want <= %d", n, fuzzScrollback)
	}
	if c := s.Cursor(); c.X < 0 || c.X >= fuzzCols || c.Y < 0 || c.Y >= fuzzRows {
		t.Fatalf("cursor escaped the screen: %+v", c)
	}
	return events
}
