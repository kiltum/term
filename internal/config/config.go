// Package config loads the terminal's TOML configuration.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"

	"github.com/kiltum/term/internal/policy"
	"github.com/kiltum/term/vt"
)

const (
	// DefaultFontSize is the default text size in sp.
	DefaultFontSize = 14
	// DefaultScrollback is the default scrollback limit.
	DefaultScrollback = vt.DefaultScrollback
)

// Theme maps the terminal's default colors and 16-color palette.
type Theme struct {
	Foreground string   `toml:"foreground"`
	Background string   `toml:"background"`
	Cursor     string   `toml:"cursor"`
	Selection  string   `toml:"selection"`
	Palette    []string `toml:"palette"`
}

// Clipboard controls OSC 52 clipboard writes.
type Clipboard struct {
	// OSC52 is policy.PolicyAsk (the default), policy.PolicyAllow or
	// policy.PolicyDeny. OSC 52 reads are always denied by the core and have no
	// configuration switch.
	OSC52 string `toml:"osc52"`
}

// Notifications controls desktop notifications from OSC 9 and OSC 777.
type Notifications struct {
	Enabled bool `toml:"enabled"`
}

// Bell controls audible bell feedback.
type Bell struct {
	Sound bool `toml:"sound"`
}

// Paste controls paste safety.
type Paste struct {
	// Warn warns before sending pastes that contain newlines or control
	// characters.
	Warn bool `toml:"warn"`
}

// Config is the resolved user configuration.
type Config struct {
	FontSize      int           `toml:"font-size"`
	Scrollback    int           `toml:"scrollback"`
	Theme         Theme         `toml:"theme"`
	Clipboard     Clipboard     `toml:"clipboard"`
	Notifications Notifications `toml:"notifications"`
	Bell          Bell          `toml:"bell"`
	Paste         Paste         `toml:"paste"`
}

var defaultPalette = [16]string{
	"#000000", "#cd0000", "#00cd00", "#cdcd00",
	"#0000ee", "#cd00cd", "#00cdcd", "#e5e5e5",
	"#7f7f7f", "#ff0000", "#00ff00", "#ffff00",
	"#5c5cff", "#ff00ff", "#00ffff", "#ffffff",
}

// Default returns the built-in configuration.
func Default() Config {
	palette := make([]string, len(defaultPalette))
	copy(palette, defaultPalette[:])
	return Config{
		FontSize:   DefaultFontSize,
		Scrollback: DefaultScrollback,
		Theme: Theme{
			Foreground: "#e5e5e5",
			Background: "#1a1a1a",
			Cursor:     "#e5e5e5",
			Selection:  "#3b82f6",
			Palette:    palette,
		},
		Clipboard: Clipboard{
			OSC52: policy.PolicyAsk,
		},
		Notifications: Notifications{Enabled: true},
		Bell:          Bell{Sound: true},
		Paste:         Paste{Warn: true},
	}
}

// DefaultPath returns the per-user config path.
func DefaultPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "term", "config.toml")
}

// Load reads path. An empty path means the default user path, and a missing
// default file yields the built-in defaults. An explicit missing path is an
// error.
func Load(path string) (Config, error) {
	if path == "" {
		path = DefaultPath()
		if path == "" {
			return Default(), nil
		}
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			return Default(), nil
		}
		if err != nil {
			return Config{}, fmt.Errorf("config: %w", err)
		}
		return Parse(data)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	return Parse(data)
}

// Parse decodes TOML over the built-in defaults.
func Parse(data []byte) (Config, error) {
	cfg := Default()
	dec := toml.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate checks ranges and color syntax.
func (c Config) Validate() error {
	if c.FontSize < 6 || c.FontSize > 200 {
		return fmt.Errorf("config: font-size must be between 6 and 200, got %d", c.FontSize)
	}
	if c.Scrollback < 0 || c.Scrollback > 1_000_000 {
		return fmt.Errorf("config: scrollback must be between 0 and 1000000, got %d", c.Scrollback)
	}
	switch c.Clipboard.OSC52 {
	case policy.PolicyAsk, policy.PolicyAllow, policy.PolicyDeny:
	default:
		return fmt.Errorf("config: clipboard.osc52 must be %q, %q or %q, got %q",
			policy.PolicyAsk, policy.PolicyAllow, policy.PolicyDeny, c.Clipboard.OSC52)
	}
	if sel, ok := vt.ParseColor(c.Theme.Selection); !ok || sel.Mode != vt.ColorRGB {
		return fmt.Errorf("config: theme.selection must be an #RRGGBB or rgb: color, got %q", c.Theme.Selection)
	}
	if len(c.Theme.Palette) != 16 {
		return fmt.Errorf("config: theme.palette must have 16 colors, got %d", len(c.Theme.Palette))
	}
	for _, spec := range []struct {
		name  string
		value string
	}{
		{"theme.foreground", c.Theme.Foreground},
		{"theme.background", c.Theme.Background},
		{"theme.cursor", c.Theme.Cursor},
		{"theme.selection", c.Theme.Selection},
	} {
		if _, ok := vt.ParseColor(spec.value); !ok {
			return fmt.Errorf("config: %s: invalid color %q", spec.name, spec.value)
		}
	}
	for i, spec := range c.Theme.Palette {
		if _, ok := vt.ParseColor(spec); !ok {
			return fmt.Errorf("config: theme.palette[%d]: invalid color %q", i, spec)
		}
	}
	return nil
}

// SelectionColor returns the configured selection highlight color.
func (t Theme) SelectionColor() vt.Color {
	c, _ := vt.ParseColor(t.Selection)
	return c
}

// Apply installs the theme on a screen.
func (t Theme) Apply(s *vt.Screen) error {
	fg, ok := vt.ParseColor(t.Foreground)
	if !ok {
		return fmt.Errorf("config: invalid foreground %q", t.Foreground)
	}
	bg, ok := vt.ParseColor(t.Background)
	if !ok {
		return fmt.Errorf("config: invalid background %q", t.Background)
	}
	cursor, ok := vt.ParseColor(t.Cursor)
	if !ok {
		return fmt.Errorf("config: invalid cursor color %q", t.Cursor)
	}
	for i, spec := range t.Palette {
		c, ok := vt.ParseColor(spec)
		if !ok {
			return fmt.Errorf("config: invalid palette color %q", spec)
		}
		s.SetPaletteColor(uint8(i), c)
	}
	s.SetDefaultColors(fg, bg, cursor)
	return nil
}
