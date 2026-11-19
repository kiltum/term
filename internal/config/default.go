package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// EnsureDefault creates the per-user config with the built-in defaults when
// neither the XDG path nor the legacy Application Support path exists. It
// returns the default path and whether a file was created. A missing HOME or
// config directory is not an error; callers keep using the built-in defaults.
//
// The file is the same commented dump as `term -dump-config`, written
// atomically with mode 0600 inside a 0700 directory, so a first launch gives
// the user a ready-to-edit configuration without changing terminal behavior.
func EnsureDefault() (path string, created bool, err error) {
	return ensureDefault(DefaultPath(), legacyDefaultPath())
}

func ensureDefault(path, legacy string) (string, bool, error) {
	if path == "" {
		return "", false, nil
	}
	if _, err := os.Stat(path); err == nil {
		return path, false, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return path, false, err
	}
	// An existing legacy config is still the user's configuration. Creating
	// the XDG file would silently take precedence over it next launch.
	if legacy != "" {
		if _, err := os.Stat(legacy); err == nil {
			return path, false, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return path, false, err
		}
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return path, false, fmt.Errorf("config: create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".config.toml-*")
	if err != nil {
		return path, false, fmt.Errorf("config: create default: %w", err)
	}
	tmpName := tmp.Name()
	remove := true
	defer func() {
		if remove {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.WriteString(DumpFor(Default(), path)); err != nil {
		_ = tmp.Close()
		return path, false, fmt.Errorf("config: write default: %w", err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return path, false, fmt.Errorf("config: chmod default: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return path, false, fmt.Errorf("config: write default: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return path, false, fmt.Errorf("config: install default: %w", err)
	}
	remove = false
	return path, true, nil
}
