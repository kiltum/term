package main

import (
	"path/filepath"
	"testing"
)

func TestGLSibling(t *testing.T) {
	cases := map[string]string{
		"/Applications/term.app/Contents/MacOS/term": "/Applications/term.app/Contents/MacOS/term-gl",
		"/opt/homebrew/bin/term":                     "/opt/homebrew/bin/term-gl",
	}
	for exe, want := range cases {
		if got := glSibling(exe); got != filepath.FromSlash(want) {
			t.Fatalf("glSibling(%q) = %q, want %q", exe, got, want)
		}
	}
}

// TestGLFallbackNeeded pins the decision: force always falls back; otherwise
// only when the Metal probe fails.
func TestGLFallbackNeeded(t *testing.T) {
	cases := []struct {
		force, metal, want bool
	}{
		{true, true, true},
		{true, false, true},
		{false, false, true},
		{false, true, false},
	}
	for _, c := range cases {
		if got := glFallbackNeeded(c.force, c.metal); got != c.want {
			t.Fatalf("glFallbackNeeded(force=%v, metal=%v) = %v, want %v", c.force, c.metal, got, c.want)
		}
	}
}
