package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestExampleConfigMatchesDefaults keeps the checked-in config.example.toml in
// sync with the dumper. Regenerate it with:
//
//	go run ./cmd/term -config /tmp/empty.toml -dump-config > config.example.toml
//
// using an empty file at /tmp/empty.toml so only the defaults are emitted.
func TestExampleConfigMatchesDefaults(t *testing.T) {
	path := filepath.Join("..", "..", "config.example.toml")
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	want := Dump(Default())
	if string(got) == want {
		return
	}

	gotLines := strings.Split(string(got), "\n")
	wantLines := strings.Split(want, "\n")
	for i := 0; i < len(gotLines) && i < len(wantLines); i++ {
		if gotLines[i] != wantLines[i] {
			t.Fatalf("%s is out of date at line %d:\n got: %q\nwant: %q\n"+
				"regenerate it with `go run ./cmd/term -config /tmp/empty.toml -dump-config > config.example.toml`",
				path, i+1, gotLines[i], wantLines[i])
		}
	}
	t.Fatalf("%s is out of date: got %d lines, want %d\n"+
		"regenerate it with `go run ./cmd/term -config /tmp/empty.toml -dump-config > config.example.toml`",
		path, len(gotLines), len(wantLines))
}
