package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kiltum/term/internal/themes"
)

func TestBuildPresentationAppliesOverrides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("font-size = 13\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	opts, err := buildPresentation(path, 17, "")
	if err != nil {
		t.Fatalf("buildPresentation: %v", err)
	}
	if int(opts.FontSize) != 17 {
		t.Fatalf("font size = %v, want CLI override 17", opts.FontSize)
	}
	if opts.Title == "" {
		t.Fatal("presentation has no default title")
	}
}

func TestBuildPresentationRejectsInvalidFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("font-size = -1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := buildPresentation(path, 0, ""); err == nil {
		t.Fatal("buildPresentation accepted an invalid file")
	}
}

func TestBuildPresentationThemeOverride(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[theme]\nname = \"default\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	opts, err := buildPresentation(path, 0, "apprentice")
	if err != nil {
		t.Fatalf("buildPresentation: %v", err)
	}
	want, err := themes.LoadBuiltin("apprentice")
	if err != nil {
		t.Fatal(err)
	}
	if opts.BackgroundColor != mustColor(want.Background) || opts.ForegroundColor != mustColor(want.Foreground) {
		t.Fatalf("theme colors = %v/%v, want apprentice %v/%v",
			opts.ForegroundColor, opts.BackgroundColor, mustColor(want.Foreground), mustColor(want.Background))
	}
	if _, err := buildPresentation(path, 0, "no-such-theme"); err == nil {
		t.Fatal("buildPresentation accepted an unknown -theme")
	}
}
