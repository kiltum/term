package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPathWatcherNoticesCreationAndEdit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	w := NewPathWatcher(path)
	if changed, err := w.Poll(); err != nil || changed {
		t.Fatalf("missing file poll = %t, %v; want false, nil", changed, err)
	}
	if err := os.WriteFile(path, []byte("font-size = 14\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if changed, err := w.Poll(); err != nil || !changed {
		t.Fatalf("created file poll = %t, %v; want true, nil", changed, err)
	}
	if changed, err := w.Poll(); err != nil || changed {
		t.Fatalf("unchanged poll = %t, %v; want false, nil", changed, err)
	}
	// Ensure a distinct size/mtime even on filesystems with coarse timestamps.
	time.Sleep(10 * time.Millisecond)
	if err := os.WriteFile(path, []byte("font-size = 15\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if changed, err := w.Poll(); err != nil || !changed {
		t.Fatalf("edited poll = %t, %v; want true, nil", changed, err)
	}
}

func TestPathWatcherDetectsHigherPrecedenceConfig(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "xdg"))
	t.Setenv("HOME", home)
	legacy := legacyDefaultPath()
	if legacy == "" {
		t.Skip("platform default and legacy config paths coincide")
	}
	if err := os.MkdirAll(filepath.Dir(legacy), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte("font-size = 14\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := NewPathWatcher("")
	if changed, _ := w.Poll(); changed {
		t.Fatal("baseline legacy file reported as changed")
	}
	def := DefaultPath()
	if err := os.MkdirAll(filepath.Dir(def), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(def, []byte("font-size = 16\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if changed, err := w.Poll(); err != nil || !changed {
		t.Fatalf("new default config poll = %t, %v; want true, nil", changed, err)
	}
}

func TestDiscoveredThemeFileIsAbsolute(t *testing.T) {
	root := t.TempDir()
	cfgDir := filepath.Join(root, "cfg")
	themeDir := filepath.Join(cfgDir, "themes")
	if err := os.MkdirAll(themeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	theme := []byte("[colors.primary]\nforeground = \"#abcdef\"\nbackground = \"#123456\"\n")
	if err := os.WriteFile(filepath.Join(themeDir, "mine.toml"), theme, 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cfgDir, "config.toml")
	if err := os.WriteFile(path, []byte("font-size = 14\n[theme]\nname = \"mine\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	cfg, err := Load("cfg/config.toml")
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(cfg.Theme.File) {
		t.Fatalf("discovered theme file = %q, want absolute", cfg.Theme.File)
	}
}
