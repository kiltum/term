package config

import (
	"os"
	"path/filepath"
	"testing"
)

// TestResolvePathPrefersLegacyWhenNewMissing pins the path used for watching
// and for resolving relative font files: the legacy Application Support file
// must win while the XDG default does not exist.
func TestResolvePathPrefersLegacyWhenNewMissing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")

	userDir, err := os.UserConfigDir()
	if err != nil {
		t.Skip("no user config directory")
	}
	legacy := filepath.Join(userDir, "term", "config.toml")
	if legacy == DefaultPath() {
		t.Skip("legacy and XDG paths are the same on this platform")
	}
	if err := os.MkdirAll(filepath.Dir(legacy), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte("font-size = 15\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ResolvePath(""); got != legacy {
		t.Fatalf("ResolvePath = %q, want legacy %q", got, legacy)
	}

	// The XDG path wins once it exists.
	if err := os.MkdirAll(filepath.Dir(DefaultPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(DefaultPath(), []byte("font-size = 17\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ResolvePath(""); got != DefaultPath() {
		t.Fatalf("ResolvePath = %q, want %q", got, DefaultPath())
	}

	// An explicit path is returned unchanged.
	if got := ResolvePath("/tmp/explicit.toml"); got != "/tmp/explicit.toml" {
		t.Fatalf("ResolvePath(explicit) = %q", got)
	}
}
