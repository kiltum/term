package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestExampleConfigMatchesDefaults keeps the checked-in config.example.toml in
// sync with the dumper. Regenerate it from the repository root with:
//
//	go run ./cmd/term -config config.example.toml -dump-config > /tmp/term.example.toml &&
//	    mv /tmp/term.example.toml config.example.toml
//
// The temporary target matters: a redirect onto the file term reads truncates
// it before the load. The header shows the path it was generated from.
func TestExampleConfigMatchesDefaults(t *testing.T) {
	path := filepath.Join("..", "..", "config.example.toml")
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	want := DumpForExplicit(Default(), "config.example.toml")
	if string(got) == want {
		return
	}

	gotLines := strings.Split(string(got), "\n")
	wantLines := strings.Split(want, "\n")
	for i := 0; i < len(gotLines) && i < len(wantLines); i++ {
		if gotLines[i] != wantLines[i] {
			t.Fatalf("%s is out of date at line %d:\n got: %q\nwant: %q\n"+
				"regenerate it with `go run ./cmd/term -config config.example.toml -dump-config > /tmp/term.example.toml && mv /tmp/term.example.toml config.example.toml`",
				path, i+1, gotLines[i], wantLines[i])
		}
	}
	t.Fatalf("%s is out of date: got %d lines, want %d\n"+
		"regenerate it with `go run ./cmd/term -config config.example.toml -dump-config > /tmp/term.example.toml && mv /tmp/term.example.toml config.example.toml`",
		path, len(gotLines), len(wantLines))
}
