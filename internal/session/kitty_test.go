package session

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kiltum/term/vt"
)

// TestKittyIcatIntegration exercises the real client against the core when
// kitty is installed. It proves both the PTY pixel winsize fields and the
// graphics query/stream path; environments without kitten skip it.
func TestKittyIcatIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("external kitten")
	}
	kitten, err := exec.LookPath("kitten")
	if err != nil {
		t.Skip("kitten is not installed")
	}
	var encoded bytes.Buffer
	src := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	src.SetNRGBA(0, 0, color.NRGBA{R: 200, G: 20, B: 30, A: 255})
	if err := png.Encode(&encoded, src); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "icon.png")
	if err := os.WriteFile(path, encoded.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	s, err := Start(Config{
		Name: kitten,
		Args: []string{"icat", path},
		Cols: 80,
		Rows: 24,
		Init: func(sc *vt.Screen) error {
			sc.SetCellSize(10, 16)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.ResizePixels(80, 24, 800, 384); err != nil {
		t.Fatal(err)
	}

	select {
	case <-s.Done():
	case <-time.After(15 * time.Second):
		t.Fatal("kitten icat did not exit")
	}

	// The reader loop may still be draining the child's final output after
	// Done; poll for the placement instead of sleeping a fixed amount.
	puts := 0
	deadline := time.Now().Add(2 * time.Second)
	for {
		s.WithScreen(func(sc *vt.Screen) {
			for _, ev := range sc.DrainEvents() {
				if ev.Kind == vt.EventImage && ev.Image != nil && ev.Image.Action == vt.ImagePut {
					puts++
				}
			}
		})
		if puts > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("image placements = %d, want 1", puts)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if puts != 1 {
		t.Fatalf("image placements = %d, want 1", puts)
	}
}
