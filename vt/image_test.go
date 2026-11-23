package vt

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strconv"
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
	if got, want := string(tm.replies), "\x1b_Gi=5,e=T,C=1,U=1;OK\x1b\\"; got != want {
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

// --- image resource accounting -------------------------------------------

func TestProtocol_OSC1337ImageMultipartUnaligned(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString(testPNG(t, 3, 2))
	tm := newTerm(20, 10)
	tm.s.SetCellSize(1, 1)
	tm.write("\x1b]1337;MultipartFile=inline=1\a")
	// Chunk boundaries deliberately do not land on a 4-byte base64 boundary.
	for i := 0; i < len(encoded); i += 5 {
		end := min(i+5, len(encoded))
		tm.write("\x1b]1337;FilePart=" + encoded[i:end] + "\a")
	}
	tm.write("\x1b]1337;FileEnd\a")
	events := imageEvents(tm.s)
	if len(events) != 1 || events[0].Width != 3 || events[0].Height != 2 {
		t.Fatalf("unaligned multipart events = %#v", events)
	}
}

func TestImageEventDoesNotCopyData(t *testing.T) {
	tm := newTerm(5, 2)
	data := []byte{1, 2, 3}
	tm.s.emitPlacedImage(data, "rgb", 1, 1, 1, 1, 1, 1, false)
	events := imageEvents(tm.s)
	if len(events) != 1 {
		t.Fatalf("events = %d", len(events))
	}
	if len(events[0].Data) == 0 || &events[0].Data[0] != &data[0] {
		t.Fatal("image event copied the payload instead of referencing it")
	}
}

func TestImagePlacementCapEmitsDelete(t *testing.T) {
	tm := newTerm(5, 2)
	data := []byte{1, 2, 3}
	for i := 0; i < maxImagePlacements+1; i++ {
		tm.s.emitPlacedImage(data, "rgb", 1, 1, 1, 1, 1, 1, false)
	}
	if got := len(tm.s.imagePlacements); got != maxImagePlacements {
		t.Fatalf("placements = %d, want %d", got, maxImagePlacements)
	}
	deleted := false
	for _, ev := range imageEvents(tm.s) {
		if ev.Action == ImageDelete && ev.Key == 1 {
			deleted = true
		}
	}
	if !deleted {
		t.Fatal("dropping the oldest anchor did not emit a keyed ImageDelete")
	}
}

func TestAltScreenClearsImagesAndSkipsReflow(t *testing.T) {
	tm := newTerm(10, 3)
	tm.s.emitPlacedImage([]byte{1}, "rgb", 1, 1, 1, 1, 1, 1, false)
	imageEvents(tm.s) // discard the put

	tm.write("\x1b[?47h")
	events := imageEvents(tm.s)
	if len(events) != 1 || events[0].Action != ImageDeleteAll {
		t.Fatalf("alt entry events = %#v", events)
	}
	if len(tm.s.imagePlacements) != 0 {
		t.Fatalf("core kept %d placements after alt entry", len(tm.s.imagePlacements))
	}

	// A placement made inside the alternate screen belongs to its own buffer;
	// a primary reflow must leave it alone.
	tm.s.emitPlacedImage([]byte{1}, "rgb", 1, 1, 1, 1, 1, 1, false)
	imageEvents(tm.s)
	tm.s.Resize(5, 3)
	if events := imageEvents(tm.s); len(events) != 0 {
		t.Fatalf("reflow touched an alternate-screen placement: %#v", events)
	}
	if len(tm.s.imagePlacements) != 1 || !tm.s.imagePlacements[0].alt {
		t.Fatalf("alt placement lost: %#v", tm.s.imagePlacements)
	}

	tm.write("\x1b[?47l")
	events = imageEvents(tm.s)
	if len(events) != 1 || events[0].Action != ImageDeleteAll {
		t.Fatalf("alt exit events = %#v", events)
	}
}

func TestED3DeletesScrollbackImagesOnly(t *testing.T) {
	tm := newTerm(4, 2)
	tm.s.emitPlacedImage([]byte{1}, "rgb", 1, 1, 1, 1, 1, 1, false)
	first := imageEvents(tm.s)
	if len(first) != 1 {
		t.Fatalf("setup placement = %#v", first)
	}
	scrollKey := first[0].Key

	// Push the placement into the scrollback.
	tm.write("\x1b[2;1H\n")
	if tm.s.ScrollbackLen() != 1 {
		t.Fatalf("setup scrollback = %d", tm.s.ScrollbackLen())
	}
	// Place a second image on the visible screen.
	tm.s.emitPlacedImage([]byte{2}, "rgb", 1, 1, 1, 1, 1, 1, false)
	visible := imageEvents(tm.s)
	if len(visible) != 1 {
		t.Fatalf("second placement = %#v", visible)
	}
	visibleKey := visible[0].Key
	total := tm.s.ScrollbackTotal()

	tm.write("\x1b[3J")
	deleted := map[uint32]bool{}
	for _, ev := range imageEvents(tm.s) {
		if ev.Action == ImageDelete {
			deleted[ev.Key] = true
		}
	}
	if !deleted[scrollKey] {
		t.Fatal("scrollback image was not deleted by ED 3")
	}
	if deleted[visibleKey] {
		t.Fatal("visible image was deleted by ED 3")
	}
	if got := tm.s.ScrollbackTotal(); got != total {
		t.Fatalf("ScrollbackTotal = %d after ED 3, want %d", got, total)
	}
	if got := len(tm.s.imagePlacements); got != 1 {
		t.Fatalf("placements after ED 3 = %d, want 1", got)
	}
}

func TestResetClearsImages(t *testing.T) {
	tm := newTerm(5, 2)
	tm.s.emitPlacedImage([]byte{1}, "rgb", 1, 1, 1, 1, 1, 1, false)
	imageEvents(tm.s)

	tm.write("\x1bc") // RIS
	events := imageEvents(tm.s)
	if len(events) != 1 || events[0].Action != ImageDeleteAll {
		t.Fatalf("RIS events = %#v", events)
	}
	if len(tm.s.imagePlacements) != 0 || tm.s.imagePlaced {
		t.Fatalf("RIS kept image state: placements=%d placed=%t", len(tm.s.imagePlacements), tm.s.imagePlaced)
	}
}

func TestHeightShrinkKeepsImageAnchors(t *testing.T) {
	tm := newTerm(4, 5)
	data := []byte{1}
	// One placement on the old top row, one on the old bottom row.
	tm.s.emitPlacedImage(data, "rgb", 1, 1, 1, 1, 1, 1, false)
	tm.write("\x1b[5;1H")
	tm.s.emitPlacedImage(data, "rgb", 1, 1, 1, 1, 1, 1, false)
	imageEvents(tm.s)

	tm.s.Resize(4, 3)
	if got := tm.s.ScrollbackLen(); got != 2 {
		t.Fatalf("scrollback len = %d, want 2", got)
	}
	if got := tm.s.ScrollbackTotal(); got != 2 {
		t.Fatalf("scrollback total = %d, want 2", got)
	}
	if got := len(tm.s.imagePlacements); got != 2 {
		t.Fatalf("placements = %d, want 2", got)
	}
	if got := tm.s.imagePlacements[0].row; got != 0 {
		t.Fatalf("top placement row = %d, want 0", got)
	}
	if got := tm.s.imagePlacements[1].row; got != 4 {
		t.Fatalf("bottom placement row = %d, want 4", got)
	}
	// A height-only resize cannot change wraps, so no image events are needed:
	// monotonic rows are unchanged and the UI subtracts the eviction count.
	for _, ev := range imageEvents(tm.s) {
		if ev.Action == ImageMove || ev.Action == ImageDelete {
			t.Fatalf("height-only resize emitted an image event: %#v", ev)
		}
	}
}

func TestKittyControlFloodBounded(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 2000; i++ {
		b.WriteString("k=1,")
	}
	controls := parseKittyControls(b.String())
	if len(controls) > 64 {
		t.Fatalf("control map has %d entries", len(controls))
	}
}

func TestKittyImageNumbers(t *testing.T) {
	tm := newTerm(20, 10)
	pixel := base64.StdEncoding.EncodeToString([]byte{255, 0, 0, 255})
	// Image numbers are client-chosen and not unique; the terminal assigns an
	// id and reports both in the acknowledgement.
	tm.write("\x1b_Ga=T,f=32,s=1,v=1,I=13;" + pixel + "\x1b\\")
	if got, want := string(tm.replies), "\x1b_Gi=1,I=13;OK\x1b\\"; got != want {
		t.Fatalf("number create reply = %q, want %q", got, want)
	}
	events := imageEvents(tm.s)
	if len(events) != 1 || events[0].Action != ImagePut || events[0].ID != 1 {
		t.Fatalf("number placement = %+v", events)
	}

	// Frame and animation commands resolve the number to the newest image id.
	tm.write("\x1b_Ga=f,f=32,s=1,v=1,I=13,q=2;" + pixel + "\x1b\\")
	events = imageEvents(tm.s)
	if len(events) != 1 || events[0].Action != ImageFrame || events[0].ID != 1 || events[0].Frame != 2 {
		t.Fatalf("number frame = %+v", events)
	}
	tm.write("\x1b_Ga=a,I=13,s=3,v=1,q=2\x1b\\")
	events = imageEvents(tm.s)
	if len(events) != 1 || events[0].Action != ImageAnimate || events[0].ID != 1 || events[0].Play != 3 {
		t.Fatalf("number animate = %+v", events)
	}

	// A second image with the same number becomes the newest one.
	tm.write("\x1b_Ga=T,f=32,s=1,v=1,I=13,q=2;" + pixel + "\x1b\\")
	events = imageEvents(tm.s)
	if len(events) != 1 || events[0].ID == 1 {
		t.Fatalf("second number image = %+v", events)
	}
	newest := events[0].ID
	tm.write("\x1b_Ga=f,f=32,s=1,v=1,I=13,q=2;" + pixel + "\x1b\\")
	events = imageEvents(tm.s)
	if len(events) != 1 || events[0].ID != newest {
		t.Fatalf("frame did not resolve the newest image: %+v", events)
	}

	// i and I in one command are invalid.
	tm.replies = nil
	tm.write("\x1b_Ga=T,f=32,s=1,v=1,i=3,I=4;AAAA\x1b\\")
	if got, want := string(tm.replies), "\x1b_Gi=3;EINVAL\x1b\\"; got != want {
		t.Fatalf("both ids reply = %q, want %q", got, want)
	}

	// Delete by number removes the newest image; later commands cannot resolve
	// that number.
	tm.replies = nil
	tm.write("\x1b_Ga=d,d=i,I=13,q=2\x1b\\")
	if events := imageEvents(tm.s); len(events) != 1 || events[0].Action != ImageDelete || events[0].ID != newest {
		t.Fatalf("number delete = %+v", events)
	}
	tm.replies = nil
	tm.write("\x1b_Ga=f,f=32,s=1,v=1,I=13;AAAA\x1b\\")
	if got, want := string(tm.replies), "\x1b_GI=13;ENOENT\x1b\\"; got != want {
		t.Fatalf("frame after number delete = %q, want %q", got, want)
	}
}

func TestKittyAnimationFrames(t *testing.T) {
	tm := newTerm(10, 5)
	pixel := base64.StdEncoding.EncodeToString([]byte{255, 0, 0, 255})
	tm.write("\x1b_Ga=T,f=32,s=1,v=1,i=7,q=2;" + pixel + "\x1b\\")
	events := imageEvents(tm.s)
	if len(events) != 1 || events[0].Action != ImagePut || events[0].ID != 7 {
		t.Fatalf("root events = %+v", events)
	}

	tm.write("\x1b_Ga=f,f=32,s=1,v=1,i=7,q=2;" + pixel + "\x1b\\")
	events = imageEvents(tm.s)
	if len(events) != 1 || events[0].Action != ImageFrame || events[0].Frame != 2 ||
		events[0].FrameGap != 40 || events[0].ImageWidth != 1 || events[0].ImageHeight != 1 {
		t.Fatalf("frame event = %+v", events)
	}

	tm.write("\x1b_Ga=a,i=7,s=3,v=1,c=2,z=25\x1b\\")
	events = imageEvents(tm.s)
	if len(events) != 1 || events[0].Action != ImageAnimate || events[0].Play != 3 ||
		events[0].Loop != 1 || events[0].CurrentFrame != 2 || events[0].Frame != 0 {
		t.Fatalf("animate event = %+v", events)
	}
	if len(tm.replies) != 0 {
		t.Fatalf("animation control replied %q, want silence", tm.replies)
	}

	// Partial frames need composition; this implementation rejects them.
	tm.replies = nil
	tm.write("\x1b_Ga=f,f=32,s=1,v=1,i=7,x=1,q=0;AAAA\x1b\\")
	if got, want := string(tm.replies), "\x1b_Gi=7;EINVAL\x1b\\"; got != want {
		t.Fatalf("partial frame reply = %q, want %q", got, want)
	}

	// e=f and e=a are supported; e=c composition is not advertised.
	tm.replies = nil
	tm.write("\x1b_Ga=q,i=7,e=f\x1b\\")
	if got, want := string(tm.replies), "\x1b_Gi=7,e=f;OK\x1b\\"; got != want {
		t.Fatalf("e=f reply = %q, want %q", got, want)
	}
	tm.replies = nil
	tm.write("\x1b_Ga=q,i=7,e=c\x1b\\")
	if got, want := string(tm.replies), "\x1b_Gi=7;OK\x1b\\"; got != want {
		t.Fatalf("e=c reply = %q, want %q", got, want)
	}
}

func TestKittyAnimationPlaceUsesCurrentFrame(t *testing.T) {
	tm := newTerm(10, 5)
	red := base64.StdEncoding.EncodeToString([]byte{255, 0, 0, 255})
	blue := base64.StdEncoding.EncodeToString([]byte{0, 0, 255, 255})
	tm.write("\x1b_Ga=t,f=32,s=1,v=1,i=8,q=2;" + red + "\x1b\\")
	tm.write("\x1b_Ga=f,f=32,s=1,v=1,i=8,q=2;" + blue + "\x1b\\")
	tm.write("\x1b_Ga=a,i=8,c=2,q=2\x1b\\")
	_ = imageEvents(tm.s)
	tm.write("\x1b_Ga=p,i=8,q=2\x1b\\")
	events := imageEvents(tm.s)
	if len(events) != 1 || events[0].Action != ImagePut || events[0].ID != 8 {
		t.Fatalf("placement events = %+v", events)
	}
	// The placement carries the root frame data so the UI can seed its frame
	// table; CurrentFrame selects the visible decoded frame.
	if !bytes.Equal(events[0].Data, []byte{255, 0, 0, 255}) {
		t.Fatalf("placement root data = %v", events[0].Data)
	}
	if events[0].CurrentFrame != 2 || events[0].Play != 0 {
		t.Fatalf("placement animation metadata = %+v", events[0])
	}
}

func TestKittyUnicodePlaceholders(t *testing.T) {
	tm := newTerm(10, 4)
	const ph = "\U0010EEEE"
	tm.write("\x1b[38;5;42m")
	tm.write(ph + "̅̅" + ph + "̅̍")
	tm.write("\r\n")
	tm.write(ph + "̍̅" + ph + "̍̍")

	cells := tm.s.Row(0)
	if cells[0].Image != 42 || cells[0].ImageRow != 0 || cells[0].ImageCol != 0 {
		t.Fatalf("cell 0,0 = %+v", cells[0])
	}
	if cells[1].Image != 42 || cells[1].ImageRow != 0 || cells[1].ImageCol != 1 {
		t.Fatalf("cell 0,1 = %+v", cells[1])
	}
	cells = tm.s.Row(1)
	if cells[0].ImageRow != 1 || cells[0].ImageCol != 0 {
		t.Fatalf("cell 1,0 = %+v", cells[0])
	}
	if cells[1].ImageRow != 1 || cells[1].ImageCol != 1 {
		t.Fatalf("cell 1,1 = %+v", cells[1])
	}
	if text := tm.s.CellText(cells[0]); text != "" {
		t.Fatalf("placeholder text = %q, want empty", text)
	}
}

func TestKittyPlaceholderInheritance(t *testing.T) {
	tm := newTerm(10, 3)
	const ph = "\U0010EEEE"
	tm.write("\x1b[38;5;42m")
	tm.write(ph + "̅" + ph + ph)
	tm.s.finalizePlaceholder()
	cells := tm.s.Row(0)
	if cells[0].ImageRow != 0 || cells[0].ImageCol != 0 {
		t.Fatalf("first = %+v", cells[0])
	}
	if cells[1].ImageRow != 0 || cells[1].ImageCol != 1 {
		t.Fatalf("inherited column = %+v", cells[1])
	}
	if cells[2].ImageRow != 0 || cells[2].ImageCol != 2 {
		t.Fatalf("second inherited column = %+v", cells[2])
	}
}

// TestPlaceholderFinalizedByEscape pins the ESC boundary: a pending Unicode
// placeholder must commit before an escape sequence moves the cursor, or the
// deferred image id is written into the cell the cursor lands on later.
func TestPlaceholderFinalizedByEscape(t *testing.T) {
	tm := newTerm(10, 3)
	const ph = "\U0010EEEE"
	tm.write("\x1b[38;5;42m" + ph)
	tm.write("\x1bM") // RI: scrolls the placeholder down one row
	tm.write("\x1b8") // DECRC: back to the top row
	tm.write("\x1bD") // IND: move down to print on the scrolled placeholder
	tm.write("x")
	if got := tm.s.CellAt(0, 0); got.Image != 0 {
		t.Fatalf("top cell = %+v, want no ghost image", got)
	}
	if got := tm.s.CellAt(0, 1); got.Image != 0 || got.Rune != 'x' {
		t.Fatalf("scrolled cell = %+v, want plain 'x'", got)
	}
}

func TestKittyVirtualPlacementEvent(t *testing.T) {
	tm := newTerm(10, 5)
	pixel := base64.StdEncoding.EncodeToString([]byte{1, 2, 3, 4})
	tm.write("\x1b_Ga=t,f=32,s=1,v=1,i=42,q=2;" + pixel + "\x1b\\")
	tm.write("\x1b_Ga=p,U=1,i=42,c=2,r=3,q=2\x1b\\")
	var ev *ImageEvent
	for _, e := range imageEvents(tm.s) {
		if e.Action == ImageVirtual {
			ev = e
		}
	}
	if ev == nil || ev.ID != 42 || ev.Cols != 2 || ev.Rows != 3 || ev.Format != "rgba" {
		t.Fatalf("virtual event = %+v", ev)
	}
	if x, y := tm.s.Cursor().X, tm.s.Cursor().Y; x != 0 || y != 0 {
		t.Fatalf("virtual placement moved the cursor to %d,%d", x, y)
	}
}

func TestKittyVirtualPlacementBoundsDisplay(t *testing.T) {
	// A 1x1 source requested as 1000x500 cells would make the renderer allocate
	// hundreds of megabytes. The core must shrink the cell span to the pixel
	// caps while keeping the requested aspect ratio.
	for _, tc := range []struct {
		name         string
		cellW, cellH int
	}{
		{"reported", 16, 32},
		{"fallback", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tm := newTerm(10, 5)
			if tc.cellW > 0 {
				tm.s.SetCellSize(tc.cellW, tc.cellH)
			}
			cellW, cellH := tm.s.imageCellSize()
			pixel := base64.StdEncoding.EncodeToString([]byte{1, 2, 3, 4})
			tm.write("\x1b_Ga=t,f=32,s=1,v=1,i=42,q=2;" + pixel + "\x1b\\")
			tm.write("\x1b_Ga=p,U=1,i=42,c=1000,r=500,q=2\x1b\\")

			var ev *ImageEvent
			for _, e := range imageEvents(tm.s) {
				if e.Action == ImageVirtual {
					ev = e
				}
			}
			if ev == nil {
				t.Fatal("no virtual placement event")
			}
			if ev.Cols < 1 || ev.Rows < 1 {
				t.Fatalf("degenerate span %dx%d", ev.Cols, ev.Rows)
			}
			if ev.Cols > maxImageCols || ev.Rows > maxImageRows {
				t.Fatalf("span %dx%d exceeds cell caps", ev.Cols, ev.Rows)
			}
			dispW := int64(ev.Cols) * int64(cellW)
			dispH := int64(ev.Rows) * int64(cellH)
			if dispW > maxImageDimension || dispH > maxImageDimension {
				t.Fatalf("display %dx%d exceeds dimension cap %d", dispW, dispH, maxImageDimension)
			}
			if area := dispW * dispH; area > maxImagePixels {
				t.Fatalf("display area %d exceeds pixel cap %d", area, maxImagePixels)
			}
			if ev.Cols < 1000 && ev.Rows < 500 {
				// Both dimensions were reduced, so the requested 2:1 aspect
				// should survive integer rounding.
				if ev.Cols != 2*ev.Rows {
					t.Fatalf("span %dx%d does not preserve the requested 2:1 aspect", ev.Cols, ev.Rows)
				}
			}
			// The stored virtual placement must match the emitted event.
			if got := tm.s.kittyVirtual[virtualKey{image: 42}]; got.cols != ev.Cols || got.rows != ev.Rows {
				t.Fatalf("stored placement = %+v, event = %dx%d", got, ev.Cols, ev.Rows)
			}
		})
	}
}

func TestKittyFrameCap(t *testing.T) {
	tm := newTerm(10, 5)
	pixel := base64.StdEncoding.EncodeToString([]byte{1, 2, 3, 4})
	tm.write("\x1b_Ga=t,f=32,s=1,v=1,i=7,q=2;" + pixel + "\x1b\\")
	tm.s.DrainEvents()

	for i := 0; i < maxStoredFrames+10; i++ {
		tm.replies = nil
		tm.write("\x1b_Ga=f,f=32,s=1,v=1,i=7;" + pixel + "\x1b\\")
		tm.s.DrainEvents()
		image := tm.s.kittyImages[7]
		if len(image.frames) > maxStoredFrames {
			t.Fatalf("frame cap not enforced: %d frames", len(image.frames))
		}
		if bytes.Contains(tm.replies, []byte("ENOSPC")) {
			if got := len(image.frames); got != maxStoredFrames {
				t.Fatalf("frames at rejection = %d, want %d", got, maxStoredFrames)
			}
			return
		}
	}
	t.Fatalf("frame cap never triggered; frames=%d", len(tm.s.kittyImages[7].frames))
}

func TestKittyImageStoreCap(t *testing.T) {
	tm := newTerm(10, 5)
	pixel := base64.StdEncoding.EncodeToString([]byte{1, 2, 3, 4})
	for i := 0; i < maxStoredImages+10; i++ {
		tm.replies = nil
		tm.write("\x1b_Ga=t,f=32,s=1,v=1,i=" + strconv.Itoa(i+1) + ";" + pixel + "\x1b\\")
		if bytes.Contains(tm.replies, []byte("ENOSPC")) {
			if got := len(tm.s.kittyImages); got != maxStoredImages {
				t.Fatalf("images at rejection = %d, want %d", got, maxStoredImages)
			}
			return
		}
		if got := len(tm.s.kittyImages); got > maxStoredImages {
			t.Fatalf("image cap not enforced: %d images", got)
		}
	}
	t.Fatalf("image cap never triggered; images=%d", len(tm.s.kittyImages))
}

func TestStoredImageCostAccountsOverhead(t *testing.T) {
	image := storedImage{frames: []kittyFrame{
		{data: make([]byte, 3)},
		{data: make([]byte, 3)},
	}}
	if got, want := image.bytes(), 6; got != want {
		t.Fatalf("payload bytes = %d, want %d", got, want)
	}
	want := storedImageOverhead + 2*storedFrameOverhead + 6
	if got := image.cost(); got != want {
		t.Fatalf("accounted cost = %d, want %d", got, want)
	}
	if cost := (storedImage{}).cost(); cost != 0 {
		t.Fatalf("zero-value image cost = %d, want 0", cost)
	}
}

func TestKittyRejectedTransmitDropsNumber(t *testing.T) {
	tm := newTerm(10, 5)
	pixel := base64.StdEncoding.EncodeToString([]byte{1, 2, 3, 4})
	tm.s.imageStoreBytes = maxStoredImageBytes - 1

	tm.write("\x1b_Ga=t,f=32,s=1,v=1,I=77;" + pixel + "\x1b\\")
	if !bytes.Contains(tm.replies, []byte("ENOSPC")) {
		t.Fatalf("rejected transmit reply = %q, want ENOSPC", tm.replies)
	}
	if _, exists := tm.s.kittyImageNumbers[77]; exists {
		t.Fatalf("rejected transmit left a number mapping: %v", tm.s.kittyImageNumbers)
	}
	if len(tm.s.kittyImages) != 0 {
		t.Fatalf("rejected transmit stored %d images", len(tm.s.kittyImages))
	}
	if tm.s.imageStoreBytes != maxStoredImageBytes-1 {
		t.Fatalf("rejected transmit changed imageStoreBytes to %d", tm.s.imageStoreBytes)
	}
}

func TestKittyDroppedEventNotAcknowledged(t *testing.T) {
	tm := newTerm(10, 5)
	pixel := base64.StdEncoding.EncodeToString([]byte{1, 2, 3, 4})
	// Saturate the queued image budget so every image event is rejected.
	tm.s.pendingImageBytes = maxPendingImageBytes

	tm.write("\x1b_Ga=T,f=32,s=1,v=1,i=5;" + pixel + "\x1b\\")
	if !bytes.Contains(tm.replies, []byte("ENOSPC")) {
		t.Fatalf("dropped placement reply = %q, want ENOSPC", tm.replies)
	}
	if bytes.Contains(tm.replies, []byte(";OK")) {
		t.Fatalf("dropped placement was acknowledged: %q", tm.replies)
	}

	tm.replies = nil
	tm.write("\x1b_Ga=f,f=32,s=1,v=1,i=5;" + pixel + "\x1b\\")
	if !bytes.Contains(tm.replies, []byte("ENOSPC")) || bytes.Contains(tm.replies, []byte(";OK")) {
		t.Fatalf("dropped frame reply = %q, want ENOSPC only", tm.replies)
	}
}
