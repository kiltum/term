package vt

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func testPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(40 * x), G: uint8(30 * y), B: 200, A: 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func imageEvents(s *Screen) []*ImageEvent {
	var out []*ImageEvent
	for _, ev := range s.DrainEvents() {
		if ev.Kind == EventImage && ev.Image != nil {
			out = append(out, ev.Image)
		}
	}
	return out
}

func TestProtocol_OSC1337IMG(t *testing.T) {
	payload := base64.StdEncoding.EncodeToString(testPNG(t, 4, 2))
	tm := newTerm(20, 10)
	tm.s.SetCellSize(10, 20)
	tm.write("\x1b]1337;File=inline=1:" + payload + "\a")

	events := imageEvents(tm.s)
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	ev := events[0]
	if ev.Action != ImagePut || ev.Width != 4 || ev.Height != 2 || ev.Format != "auto" {
		t.Fatalf("image = %#v", ev)
	}
	if ev.Cols != 1 || ev.Rows != 1 || ev.Column != 0 || ev.DocumentRow != 0 {
		t.Fatalf("placement = %#v", ev)
	}
	if len(ev.Data) != len(testPNG(t, 4, 2)) {
		t.Fatalf("data length = %d", len(ev.Data))
	}
	if x, y := tm.s.Cursor().X, tm.s.Cursor().Y; x != 0 || y != 1 {
		t.Fatalf("cursor = %d,%d, want 0,1", x, y)
	}
}

func TestProtocol_OSC1337ImageMultipart(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString(testPNG(t, 3, 3))
	tm := newTerm(20, 10)
	tm.s.SetCellSize(1, 1)
	tm.write("\x1b]1337;MultipartFile=inline=1\a")
	for i := 0; i < len(encoded); i += 8 {
		end := min(i+8, len(encoded))
		tm.write("\x1b]1337;FilePart=" + encoded[i:end] + "\a")
	}
	tm.write("\x1b]1337;FileEnd\a")
	events := imageEvents(tm.s)
	if len(events) != 1 || events[0].Width != 3 || events[0].Height != 3 {
		t.Fatalf("multipart events = %#v", events)
	}
}

func TestProtocol_OSC1337ImageSizingAndDownload(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString(testPNG(t, 10, 10))
	tm := newTerm(20, 10)
	tm.s.SetCellSize(10, 20)
	// width=2 cells, auto height: 20x20 pixels.
	tm.write("\x1b]1337;File=inline=1;width=2:" + encoded + "\a")
	events := imageEvents(tm.s)
	if len(events) != 1 || events[0].Cols != 2 || events[0].Rows != 1 || events[0].DisplayWidth != 20 || events[0].DisplayHeight != 20 {
		t.Fatalf("sized image = %#v", events)
	}

	// inline=0 is a download request, not an inline image.
	tm.write("\x1b]1337;File=inline=0:" + encoded + "\a")
	if events := imageEvents(tm.s); len(events) != 0 {
		t.Fatalf("download produced image events: %#v", events)
	}
}

func TestProtocol_APCKitty(t *testing.T) {
	pixels := []byte{
		255, 0, 0, 255, 0, 255, 0, 255,
		0, 0, 255, 255, 255, 255, 0, 255,
	}
	payload := base64.StdEncoding.EncodeToString(pixels)
	tm := newTerm(20, 10)
	tm.s.SetCellSize(10, 20)
	tm.write("\x1b_Ga=T,f=32,s=2,v=2,i=7,q=2;" + payload + "\x1b\\")

	events := imageEvents(tm.s)
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	ev := events[0]
	if ev.ID != 7 || ev.Format != "rgba" || ev.Width != 2 || ev.Height != 2 || ev.Cols != 1 || ev.Rows != 1 {
		t.Fatalf("kitty image = %#v", ev)
	}
	if len(tm.replies) != 0 {
		t.Fatalf("quiet transmission replied %q", tm.replies)
	}
}

func TestProtocol_APCKittyQueries(t *testing.T) {
	tm := newTerm(20, 10)
	tm.write("\x1b_Ga=q,i=3,t=d,f=24,s=1,v=1;AAAA\x1b\\")
	if got, want := string(tm.replies), "\x1b_Gi=3;OK\x1b\\"; got != want {
		t.Fatalf("query reply = %q, want %q", got, want)
	}
	tm.replies = nil
	tm.write("\x1b_Ga=q,i=5,e=T,U=1,C=1\x1b\\")
	if got, want := string(tm.replies), "\x1b_Gi=5,e=T,C=1;OK\x1b\\"; got != want {
		t.Fatalf("feature reply = %q, want %q", got, want)
	}
	tm.replies = nil
	tm.write("\x1b_Ga=q,i=6,t=f\x1b\\")
	if got, want := string(tm.replies), "\x1b_Gi=6;EBADF\x1b\\"; got != want {
		t.Fatalf("file query reply = %q, want %q", got, want)
	}
}

func TestProtocol_APCKittyChunkedAndStored(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString(testPNG(t, 2, 2))
	tm := newTerm(20, 10)
	tm.s.SetCellSize(10, 20)
	// Chunked PNG transmission, quiet.
	first := encoded[:8]
	rest := encoded[8:]
	tm.write("\x1b_Ga=T,f=100,i=9,q=2,m=1;" + first + "\x1b\\")
	if events := imageEvents(tm.s); len(events) != 0 {
		t.Fatalf("displayed incomplete transfer: %#v", events)
	}
	tm.write("\x1b_Gm=0;" + rest + "\x1b\\")
	events := imageEvents(tm.s)
	if len(events) != 1 || events[0].ID != 9 || events[0].Format != "png" {
		t.Fatalf("chunked image = %#v", events)
	}
	tm.s.DrainEvents()

	// Transmit-only, then place by id at the current cursor.
	pixels := base64.StdEncoding.EncodeToString([]byte{1, 2, 3, 255})
	tm.write("\x1b_Ga=t,f=32,s=1,v=1,i=11,q=2;" + pixels + "\x1b\\")
	if events := imageEvents(tm.s); len(events) != 0 {
		t.Fatalf("transmit displayed an image: %#v", events)
	}
	tm.write("\x1b_Ga=p,i=11,q=2\x1b\\")
	events = imageEvents(tm.s)
	if len(events) != 1 || events[0].ID != 11 || events[0].Width != 1 {
		t.Fatalf("stored placement = %#v", events)
	}
}

func TestKittyCompressedStream(t *testing.T) {
	// kitty icat streams zlib-compressed RGBA with the final base64 padding
	// omitted on the last chunk.
	raw := []byte{255, 0, 0, 255, 0, 255, 0, 255, 0, 0, 255, 255, 255, 255, 0, 255}
	var compressed bytes.Buffer
	zw := zlib.NewWriter(&compressed)
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	encoded := base64.RawStdEncoding.EncodeToString(compressed.Bytes())
	tm := newTerm(20, 10)
	tm.s.SetCellSize(10, 20)
	tm.write("\x1b_Ga=T,q=2,o=z,m=1,s=2,v=2;" + encoded[:4] + "\x1b\\")
	tm.write("\x1b_Gm=0;" + encoded[4:] + "\x1b\\")
	events := imageEvents(tm.s)
	if len(events) != 1 || events[0].Format != "rgba" || events[0].Width != 2 || events[0].Height != 2 {
		t.Fatalf("compressed image = %#v", events)
	}
	if !bytes.Equal(events[0].Data, raw) {
		t.Fatalf("decompressed data = %v", events[0].Data)
	}
}

func TestImageLimitsAndMalformed(t *testing.T) {
	tm := newTerm(20, 10)
	tm.s.SetCellSize(8, 16)
	for _, seq := range []string{
		"\x1b]1337;File=inline=1:not base64!\a",
		"\x1b]1337;File=inline=1:" + strings.Repeat("A", 32) + "\a",
		"\x1b_Ga=T,f=24,s=2,v=2;AAAA\x1b\\",
		"\x1b_Ga=T,f=32,s=0,v=0;AAAA\x1b\\",
		"\x1b_Ga=T,t=f,f=100;AAAA\x1b\\",
		"\x1b_Gm=1;AAAA\x1b\\",
		"\x1b_Gm=0;AAAA\x1b\\",
	} {
		tm.write(seq)
		if events := imageEvents(tm.s); len(events) != 0 {
			t.Fatalf("%q produced events %#v", seq, events)
		}
	}
}

func TestKittyDeleteClearsImages(t *testing.T) {
	pixels := base64.StdEncoding.EncodeToString([]byte{1, 2, 3, 4})
	tm := newTerm(20, 10)
	tm.s.SetCellSize(8, 16)
	tm.write("\x1b_Ga=T,f=32,s=1,v=1,i=4,q=2;" + pixels + "\x1b\\")
	tm.s.DrainEvents()
	tm.write("\x1b_Ga=d,d=i,i=4,q=2\x1b\\")
	events := imageEvents(tm.s)
	if len(events) != 1 || events[0].Action != ImageDelete || events[0].ID != 4 {
		t.Fatalf("delete events = %#v", events)
	}
}

func TestImageMovesWithReflow(t *testing.T) {
	payload := base64.StdEncoding.EncodeToString(testPNG(t, 1, 1))
	tm := newTerm(20, 20)
	tm.s.SetCellSize(1, 1)
	tm.write(strings.Repeat("a", 25))
	tm.write("\x1b[3;1H")
	tm.write("\x1b]1337;File=inline=1;width=1:" + payload + "\a")
	events := imageEvents(tm.s)
	if len(events) != 1 || events[0].DocumentRow != 2 {
		t.Fatalf("initial placement = %#v", events)
	}
	key := events[0].Key

	tm.s.Resize(10, 20)
	moved := false
	for _, ev := range imageEvents(tm.s) {
		if ev.Action == ImageMove && ev.Key == key {
			moved = true
			// The logical text line above grew by one row; the bottom-anchored
			// viewport scrolled one line, so the image stays on visible row 2
			// but remains after the reflowed text.
			if ev.DocumentRow != 2 {
				t.Fatalf("moved row = %d, want 2", ev.DocumentRow)
			}
		}
	}
	if !moved {
		t.Fatal("resize did not emit an image move")
	}
}

func TestImageMoveKeepsOldestPlacement(t *testing.T) {
	// Reflow can grow the retained scrollback beyond the cumulative push
	// count, making an old placement's monotonic row negative. That is a valid
	// coordinate, not a deletion.
	payload := base64.StdEncoding.EncodeToString(testPNG(t, 1, 1))
	tm := newTerm(20, 4)
	tm.s.SetCellSize(1, 1)
	tm.s.SetScrollback(100)
	tm.write("\x1b]1337;File=inline=1;width=1:" + payload + "\a")
	first := imageEvents(tm.s)
	if len(first) != 1 {
		t.Fatal("first placement missing")
	}
	key := first[0].Key
	tm.write(strings.Repeat("a", 25))
	for i := 0; i < 6; i++ {
		tm.write("\r\n")
	}
	tm.write("\x1b]1337;File=inline=1;width=1:" + payload + "\a")
	imageEvents(tm.s)

	tm.s.Resize(10, 4)
	if tm.s.ScrollbackLen() <= tm.s.ScrollbackTotal() {
		t.Fatalf("test did not create negative eviction: retained=%d total=%d",
			tm.s.ScrollbackLen(), tm.s.ScrollbackTotal())
	}
	found := false
	for _, ev := range imageEvents(tm.s) {
		if ev.Action == ImageDelete && ev.Key == key {
			t.Fatal("reflow deleted the oldest image instead of moving it")
		}
		if ev.Action == ImageMove && ev.Key == key {
			found = true
			if ev.DocumentRow >= 0 {
				t.Fatalf("oldest move row = %d, want a negative monotonic row", ev.DocumentRow)
			}
		}
	}
	if !found {
		t.Fatal("oldest image was not moved")
	}
}
