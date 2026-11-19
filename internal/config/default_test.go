package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureDefaultCreatesCommentedConfig(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "term", "config.toml")
	legacy := filepath.Join(root, "legacy", "term", "config.toml")

	got, created, err := ensureDefault(path, legacy)
	if err != nil {
		t.Fatal(err)
	}
	if !created || got != path {
		t.Fatalf("ensureDefault = %q, %v; want %q, true", got, created, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != DumpFor(Default(), path) {
		t.Fatal("first-run config is not the default dump")
	}
	if _, err := Parse(data); err != nil {
		t.Fatalf("first-run config does not parse: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("config mode = %o, want 600", got)
	}
	dirInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if got := dirInfo.Mode().Perm(); got != 0o700 {
		t.Fatalf("config dir mode = %o, want 700", got)
	}

	// A second launch keeps the file exactly as the user left it.
	if err := os.WriteFile(path, []byte("# edited\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, created, err := ensureDefault(path, legacy); err != nil || created {
		t.Fatalf("second ensureDefault = created %v, err %v", created, err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "# edited\n" {
		t.Fatalf("existing config changed: %q, %v", data, err)
	}
}

func TestEnsureDefaultRespectsLegacyConfig(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "term", "config.toml")
	legacy := filepath.Join(root, "legacy", "term", "config.toml")
	if err := os.MkdirAll(filepath.Dir(legacy), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte("# legacy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, created, err := ensureDefault(path, legacy); err != nil || created {
		t.Fatalf("legacy config still caused creation: created %v, err %v", created, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("default config exists after legacy skip: %v", err)
	}
}

func TestEnsureDefaultWithoutPath(t *testing.T) {
	if _, created, err := ensureDefault("", ""); err != nil || created {
		t.Fatalf("empty path = created %v, err %v", created, err)
	}
}
