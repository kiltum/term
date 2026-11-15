package icon

import (
	"bytes"
	"image/png"
	"testing"
)

func TestEmbeddedPNG(t *testing.T) {
	if len(PNG) == 0 {
		t.Fatal("embedded PNG is empty")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(PNG))
	if err != nil {
		t.Fatalf("embedded PNG does not decode: %v", err)
	}
	if cfg.Width != 512 || cfg.Height != 512 {
		t.Fatalf("embedded PNG is %dx%d, want 512x512", cfg.Width, cfg.Height)
	}
}
