package main

import (
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"

	"github.com/kiltum/term/internal/config"
	"github.com/kiltum/term/internal/presentation"
)

// loadBackground decodes the configured window background image. An empty
// image path means no background. Decode failures are returned so startup and
// live reload can keep the previous state.
func loadBackground(cfg config.Background) (*presentation.Background, error) {
	if cfg.Image == "" {
		return nil, nil
	}
	f, err := os.Open(cfg.Image)
	if err != nil {
		return nil, fmt.Errorf("background image: %w", err)
	}
	defer func() { _ = f.Close() }()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("background image %s: %w", cfg.Image, err)
	}
	fit := cfg.Fit
	if fit == "" {
		fit = "cover"
	}
	return &presentation.Background{Src: img, Fit: fit, Opacity: float32(cfg.Opacity)}, nil
}
