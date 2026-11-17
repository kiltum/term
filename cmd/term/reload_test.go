package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBuildPresentationAppliesOverrides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("font-size = 13\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	opts, err := buildPresentation(path, 17)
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
	if _, err := buildPresentation(path, 0); err == nil {
		t.Fatal("buildPresentation accepted an invalid file")
	}
}
