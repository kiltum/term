package main

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"strings"
	"testing"

	"github.com/kiltum/term/vt"
)

func TestICatGIFComposition(t *testing.T) {
	data, err := os.ReadFile("../../tests/horse.gif")
	if err != nil {
		t.Skip("horse.gif is not installed")
	}
	frames, err := imageFramesFor(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) < 2 {
		t.Fatalf("GIF frames = %d, want animation", len(frames))
	}
	if frames[0].delay <= 0 {
		t.Fatalf("first frame delay = %d", frames[0].delay)
	}
	for i, f := range frames {
		img, err := png.Decode(bytes.NewReader(f.png))
		if err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
		if img.Bounds().Dx() != 480 || img.Bounds().Dy() != 258 {
			t.Fatalf("frame %d size = %v", i, img.Bounds())
		}
	}
}

func TestICatFitCellsAndPlaceholder(t *testing.T) {
	data, err := os.ReadFile("../../tests/rose_small.jpg")
	if err != nil {
		t.Skip("rose_small.jpg is not installed")
	}
	frames, err := imageFramesFor(data)
	if err != nil {
		t.Fatal(err)
	}
	cols, rows := fitCells(frames[0], 80, 24, 8, 16, 0, 0)
	if cols < 1 || rows < 1 || cols >= 80 || rows >= 24 {
		t.Fatalf("fit = %dx%d", cols, rows)
	}
	var out bytes.Buffer
	if err := writePlaceholderImage(&out, 42, frames[0], 2, 2); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	if !strings.Contains(text, "a=p,U=1,i=42,c=2,r=2") {
		t.Fatalf("placeholder output lacks virtual placement: %q", text)
	}
	if strings.Count(text, string(rune(0x10EEEE))) != 4 {
		t.Fatalf("placeholder count = %d, want 4", strings.Count(text, string(rune(0x10EEEE))))
	}
}

func TestICatOutputRoutes(t *testing.T) {
	var out bytes.Buffer
	frame := imageFrame{png: encodeTestPNG(t), delay: 20}
	if err := writeDirectImage(&out, 7, []imageFrame{frame}, 2, 2, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "a=T,f=100,i=7") {
		t.Fatalf("direct output = %q", out.String())
	}
	id := imageID(0)
	if id == 0 || id >= 1<<24 {
		t.Fatalf("image id = %d", id)
	}
}

func encodeTestPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestICatOutputThroughCore(t *testing.T) {
	data, err := os.ReadFile("../../tests/horse.gif")
	if err != nil {
		t.Skip("horse.gif is not installed")
	}
	frames, err := imageFramesFor(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) < 3 {
		t.Skip("GIF has too few frames")
	}
	var out bytes.Buffer
	if err := writeDirectImage(&out, 77, frames[:3], 10, 5, false); err != nil {
		t.Fatal(err)
	}
	sc := vt.New(40, 20)
	sc.Write(out.Bytes())
	var puts, frameEvents, animates int
	for _, ev := range sc.DrainEvents() {
		if ev.Kind != vt.EventImage || ev.Image == nil {
			continue
		}
		switch ev.Image.Action {
		case vt.ImagePut:
			puts++
		case vt.ImageFrame:
			frameEvents++
		case vt.ImageAnimate:
			animates++
		case vt.ImageDelete, vt.ImageDeleteAll, vt.ImageMove, vt.ImageVirtual:
			// Not produced by this direct-placement path.
		}
	}
	if puts != 1 || frameEvents != 2 || animates < 1 {
		t.Fatalf("core events: put=%d frames=%d animate=%d", puts, frameEvents, animates)
	}
}

func TestICatPlaceholderOutputThroughCore(t *testing.T) {
	data, err := os.ReadFile("../../tests/rose_small.jpg")
	if err != nil {
		t.Skip("rose_small.jpg is not installed")
	}
	frames, err := imageFramesFor(data)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := writePlaceholderImage(&out, 42, frames[0], 2, 2); err != nil {
		t.Fatal(err)
	}
	sc := vt.New(20, 6)
	sc.Write(out.Bytes())
	virtual := false
	for _, ev := range sc.DrainEvents() {
		if ev.Kind == vt.EventImage && ev.Image != nil && ev.Image.Action == vt.ImageVirtual {
			virtual = true
		}
	}
	if !virtual {
		t.Fatal("core did not emit a virtual placement")
	}
	cells := sc.Row(0)
	if cells[0].Image != 42 || cells[0].ImageRow != 0 || cells[0].ImageCol != 0 ||
		cells[1].Image != 42 || cells[1].ImageCol != 1 {
		t.Fatalf("placeholder cells = %+v %+v", cells[0], cells[1])
	}
}
