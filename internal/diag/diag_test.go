//go:build unix

package diag

import (
	"os"
	"strings"
	"testing"
)

func TestDumpWritesGoroutineStacks(t *testing.T) {
	path, err := Dump()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })
	if path != DumpPath() {
		t.Fatalf("path = %q, want %q", path, DumpPath())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "term ") || !strings.Contains(text, "goroutine ") {
		t.Fatalf("dump lacks identity or stacks:\n%s", text[:min(len(text), 400)])
	}
	if info, err := os.Stat(path); err != nil {
		t.Fatal(err)
	} else if info.Mode().Perm() != 0o600 {
		t.Fatalf("dump mode = %o, want 600", info.Mode().Perm())
	}
}
