// Package state stores per-user runtime state that should survive a restart:
// the last window frame and the directory a new session should start in. It is
// deliberately separate from config: state changes frequently, is machine
// specific and must never be required for startup.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Version is the on-disk schema version.
const Version = 1

// Window is the last main window frame in macOS screen points. Width and
// Height are validated by the platform before they are applied.
type Window struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Valid reports whether the frame has usable dimensions.
func (w Window) Valid() bool { return w.Width > 0 && w.Height > 0 }

// State is the persisted runtime state.
type State struct {
	Version       int     `json:"version"`
	Window        *Window `json:"window,omitempty"`
	LastDirectory string  `json:"last_directory,omitempty"`
}

// Dir returns the per-user state directory. XDG_STATE_HOME is honored when it
// is absolute; otherwise ~/.local/state/term is used. The config directory is
// not used: state is machine-specific and changes often.
func Dir() string {
	if xdg := os.Getenv("XDG_STATE_HOME"); xdg != "" && filepath.IsAbs(xdg) {
		return filepath.Join(xdg, "term")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".local", "state", "term")
	}
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "term")
	}
	return ""
}

// DefaultPath returns the state file path.
func DefaultPath() string {
	dir := Dir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "state.json")
}

// Load reads a state file. A missing file is not an error for startup; callers
// can use errors.Is(err, os.ErrNotExist) to keep defaults.
func Load(path string) (State, error) {
	if path == "" {
		return State{}, errors.New("state: empty path")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return State{}, fmt.Errorf("state: %w", err)
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return State{}, fmt.Errorf("state: %w", err)
	}
	if st.Version != Version {
		return State{}, fmt.Errorf("state: unsupported version %d", st.Version)
	}
	if st.Window != nil && !st.Window.Valid() {
		st.Window = nil
	}
	if st.LastDirectory != "" && !filepath.IsAbs(st.LastDirectory) {
		st.LastDirectory = ""
	}
	return st, nil
}

// Save writes st atomically with private permissions. Unknown fields in an
// existing file are not preserved; state is a small advisory snapshot.
func Save(path string, st State) error {
	if path == "" {
		return errors.New("state: empty path")
	}
	st.Version = Version
	if st.Window != nil && !st.Window.Valid() {
		st.Window = nil
	}
	if st.LastDirectory != "" && !filepath.IsAbs(st.LastDirectory) {
		st.LastDirectory = ""
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("state: %w", err)
	}
	data = append(data, '\n')

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("state: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".state-*.tmp")
	if err != nil {
		return fmt.Errorf("state: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("state: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("state: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("state: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("state: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("state: %w", err)
	}
	return nil
}
