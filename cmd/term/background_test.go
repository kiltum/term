package main

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/kiltum/term/internal/config"
)

func TestLoadBackground(t *testing.T) {
	if bg, err := loadBackground(config.Background{}); err != nil || bg != nil {
		t.Fatalf("empty background = %+v, %v; want nil, nil", bg, err)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "wall.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.SetRGBA(0, 0, color.RGBA{R: 255, A: 255})
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	bg, err := loadBackground(config.Background{Image: path, Fit: "contain", Opacity: 0.5})
	if err != nil {
		t.Fatal(err)
	}
	if bg == nil || bg.Src == nil || bg.Fit != "contain" || bg.Opacity != 0.5 {
		t.Fatalf("background = %+v", bg)
	}

	if _, err := loadBackground(config.Background{Image: filepath.Join(dir, "missing.png")}); err == nil {
		t.Fatal("a missing background image was accepted")
	}
	bad := filepath.Join(dir, "bad.png")
	if err := os.WriteFile(bad, []byte("not a png"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadBackground(config.Background{Image: bad}); err == nil {
		t.Fatal("an invalid background image was accepted")
	}
}
