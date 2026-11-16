package state

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDirFollowsXDG(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", "")
	if got, want := Dir(), filepath.Join(home, ".local", "state", "term"); got != want {
		t.Fatalf("Dir = %q, want %q", got, want)
	}
	xdg := filepath.Join(home, "state")
	t.Setenv("XDG_STATE_HOME", xdg)
	if got, want := Dir(), filepath.Join(xdg, "term"); got != want {
		t.Fatalf("XDG Dir = %q, want %q", got, want)
	}
	t.Setenv("XDG_STATE_HOME", "relative")
	if got, want := Dir(), filepath.Join(home, ".local", "state", "term"); got != want {
		t.Fatalf("relative-XDG Dir = %q, want %q", got, want)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	in := State{LastDirectory: "/Users/example/project"}
	if err := Save(path, in); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("state mode = %v, want 0600", info.Mode().Perm())
	}
	out, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if out.Version != Version || out.LastDirectory != in.LastDirectory {
		t.Fatalf("round trip = %+v", out)
	}
}

func TestLoadIgnoresLegacyWindow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	legacy := `{"version":1,"window":{"x":10,"y":20,"width":1200,"height":800},"last_directory":"/tmp"}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if out.LastDirectory != "/tmp" {
		t.Fatalf("last directory = %q, want /tmp", out.LastDirectory)
	}
}

func TestLoadMissingAndMalformed(t *testing.T) {
	dir := t.TempDir()
	if _, err := Load(filepath.Join(dir, "missing.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing error = %v", err)
	}
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(bad); err == nil {
		t.Fatal("malformed state was accepted")
	}
	future := filepath.Join(dir, "future.json")
	if err := os.WriteFile(future, []byte(`{"version":99}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(future); err == nil {
		t.Fatal("future state version was accepted")
	}
}

func TestSaveSanitizesAndKeepsPrivateDir(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "state.json")
	in := State{LastDirectory: "relative/path"}
	if err := Save(path, in); err != nil {
		t.Fatal(err)
	}
	out, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if out.LastDirectory != "" {
		t.Fatalf("sanitized state = %+v", out)
	}
	info, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("state dir mode = %v, want private", info.Mode().Perm())
	}
}
