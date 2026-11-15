// Package config loads the terminal's TOML configuration.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/kiltum/term/internal/policy"
	"github.com/kiltum/term/internal/themes"
	"github.com/kiltum/term/vt"
)

const (
	// DefaultFontSize is the default text size in sp.
	DefaultFontSize = 14
	// DefaultScrollback is the default scrollback limit.
	DefaultScrollback = vt.DefaultScrollback
	// DefaultLineHeight is the cell height multiplier.
	DefaultLineHeight = 1.0
	// DefaultScrollMultiplier is the number of lines per wheel notch.
	DefaultScrollMultiplier = 3.0
	// DefaultWindowWidth is the initial window width in dp.
	DefaultWindowWidth = 900
	// DefaultWindowHeight is the initial window height in dp.
	DefaultWindowHeight = 600
	// DefaultThemeName selects the built-in theme.
	DefaultThemeName = "default"
	// DefaultCursorStyle is the initial DECSCUSR style.
	DefaultCursorStyle = "block"
)

// Theme maps the terminal's default colors and 16-color palette.
type Theme struct {
	// Name selects a built-in theme. Empty when File is used.
	Name string `toml:"name"`
	// File is a theme file path (.conf, .toml, .yaml, .itermcolors, .terminal).
	// Mutually exclusive with Name.
	File       string   `toml:"file"`
	Foreground string   `toml:"foreground"`
	Background string   `toml:"background"`
	Cursor     string   `toml:"cursor"`
	Selection  string   `toml:"selection"`
	Palette    []string `toml:"palette"`
}

// Window controls the initial window.
type Window struct {
	Title  string `toml:"title"`
	Width  int    `toml:"width"`
	Height int    `toml:"height"`
}

// Shell selects the program started in the terminal.
type Shell struct {
	// Program is the shell executable. Empty uses $SHELL (or /bin/sh); -e
	// overrides the whole shell configuration.
	Program string   `toml:"program"`
	Args    []string `toml:"args"`
	// WorkingDirectory starts the shell here; empty uses the current directory.
	WorkingDirectory string `toml:"working-directory"`
}

// Cursor controls the initial cursor appearance. Applications can override it
// with DECSCUSR.
type Cursor struct {
	// Style is "block", "bar" or "underline".
	Style string `toml:"style"`
	Blink bool   `toml:"blink"`
}

// Selection controls selection behavior.
type Selection struct {
	// CopyOnSelect copies a completed mouse selection automatically.
	CopyOnSelect bool `toml:"copy-on-select"`
	// ClearOnCopy clears the selection after Cmd+C.
	ClearOnCopy bool `toml:"clear-on-copy"`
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
	// FontFamily is an installed font family name; empty uses built-in Go Mono.
	FontFamily string `toml:"font-family"`
	// FontFile is a font file path and overrides FontFamily.
	FontFile string `toml:"font-file"`
	// FontIndex selects a face inside a .ttc/.otc collection.
	FontIndex int `toml:"font-index"`
	// FontSize is the font size in sp.
	FontSize int `toml:"font-size"`
	// LineHeight multiplies the font's natural line height.
	LineHeight float64 `toml:"line-height"`
	// Scrollback is the number of retained lines.
	Scrollback int `toml:"scrollback"`
	// ScrollMultiplier is the number of lines scrolled per wheel notch when the
	// application does not receive mouse reports.
	ScrollMultiplier float64 `toml:"scroll-multiplier"`

	Window        Window            `toml:"window"`
	Shell         Shell             `toml:"shell"`
	Env           map[string]string `toml:"env"`
	Theme         Theme             `toml:"theme"`
	Cursor        Cursor            `toml:"cursor"`
	Clipboard     Clipboard         `toml:"clipboard"`
	Notifications Notifications     `toml:"notifications"`
	Bell          Bell              `toml:"bell"`
	Paste         Paste             `toml:"paste"`
	Selection     Selection         `toml:"selection"`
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
		FontSize:         DefaultFontSize,
		LineHeight:       DefaultLineHeight,
		Scrollback:       DefaultScrollback,
		ScrollMultiplier: DefaultScrollMultiplier,
		Window: Window{
			Title:  "term",
			Width:  DefaultWindowWidth,
			Height: DefaultWindowHeight,
		},
		Shell: Shell{Args: []string{}},
		Env:   map[string]string{},
		Theme: Theme{
			Name:       DefaultThemeName,
			Foreground: "#e5e5e5",
			Background: "#1a1a1a",
			Cursor:     "#e5e5e5",
			Selection:  "#3b82f6",
			Palette:    palette,
		},
		Cursor: Cursor{Style: DefaultCursorStyle, Blink: false},
		Clipboard: Clipboard{
			OSC52: policy.PolicyAsk,
		},
		Notifications: Notifications{Enabled: true},
		Bell:          Bell{Sound: true},
		Paste:         Paste{Warn: true},
		Selection:     Selection{},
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
		return parse(data, filepath.Dir(path))
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	return parse(data, filepath.Dir(path))
}

// Parse decodes TOML over the built-in defaults. Relative theme paths are
// resolved against the current directory; Load resolves them against the
// config file's directory instead.
func Parse(data []byte) (Config, error) { return parse(data, "") }

func parse(data []byte, baseDir string) (Config, error) {
	cfg := Default()
	dec := toml.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	if err := applyTheme(&cfg, data, baseDir); err != nil {
		return Config{}, err
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// applyTheme selects the named built-in theme or loads the theme file, then
// overlays the color keys the user wrote explicitly.
func applyTheme(cfg *Config, data []byte, baseDir string) error {
	var tree map[string]any
	if err := toml.Unmarshal(data, &tree); err != nil {
		// The strict decode above already reported the useful parse error.
		return fmt.Errorf("config: %w", err)
	}
	var section map[string]any
	if raw, ok := tree["theme"]; ok {
		section, _ = raw.(map[string]any)
	}
	present := func(key string) bool {
		if section == nil {
			return false
		}
		_, ok := section[key]
		return ok
	}

	decoded := cfg.Theme
	fileSet := present("file") && decoded.File != ""
	nameSet := present("name") && decoded.Name != ""
	if fileSet && nameSet {
		return fmt.Errorf("config: theme.name and theme.file are mutually exclusive")
	}

	var base themes.Theme
	switch {
	case fileSet:
		path := decoded.File
		if !filepath.IsAbs(path) && baseDir != "" {
			path = filepath.Join(baseDir, path)
		}
		t, err := themes.LoadFile(path)
		if err != nil {
			return fmt.Errorf("config: theme.file %q: %w", path, err)
		}
		base = t
		decoded.File = path
		decoded.Name = ""
	case nameSet || decoded.Name != "":
		name := decoded.Name
		if name == "" {
			name = DefaultThemeName
		}
		t, ok := themes.Builtin(name)
		if !ok {
			return fmt.Errorf("config: unknown theme.name %q (available: %s)",
				name, strings.Join(themes.Names(), ", "))
		}
		base = t
		decoded.Name = strings.ToLower(name)
	default:
		t, _ := themes.Builtin(DefaultThemeName)
		base = t
		decoded.Name = DefaultThemeName
	}

	if present("foreground") {
		base.Foreground = decoded.Foreground
	}
	if present("background") {
		base.Background = decoded.Background
	}
	if present("cursor") {
		base.Cursor = decoded.Cursor
	}
	if present("selection") {
		base.Selection = decoded.Selection
	}
	if present("palette") {
		if len(decoded.Palette) != 16 {
			return fmt.Errorf("config: theme.palette must have 16 colors, got %d", len(decoded.Palette))
		}
		copy(base.Palette[:], decoded.Palette)
	}
	cfg.Theme = Theme{
		Name:       decoded.Name,
		File:       decoded.File,
		Foreground: base.Foreground,
		Background: base.Background,
		Cursor:     base.Cursor,
		Selection:  base.Selection,
		Palette:    append([]string(nil), base.Palette[:]...),
	}
	return nil
}

// Validate checks ranges and color syntax.
func (c Config) Validate() error {
	if c.FontSize < 6 || c.FontSize > 200 {
		return fmt.Errorf("config: font-size must be between 6 and 200, got %d", c.FontSize)
	}
	if c.FontIndex < 0 || c.FontIndex > 1000 {
		return fmt.Errorf("config: font-index must be between 0 and 1000, got %d", c.FontIndex)
	}
	if c.FontFamily != "" && c.FontIndex != 0 {
		return fmt.Errorf("config: font-index only applies with font-file")
	}
	if c.LineHeight < 0.5 || c.LineHeight > 3 {
		return fmt.Errorf("config: line-height must be between 0.5 and 3, got %g", c.LineHeight)
	}
	if c.Scrollback < 0 || c.Scrollback > 1_000_000 {
		return fmt.Errorf("config: scrollback must be between 0 and 1000000, got %d", c.Scrollback)
	}
	if c.ScrollMultiplier < 0.1 || c.ScrollMultiplier > 100 {
		return fmt.Errorf("config: scroll-multiplier must be between 0.1 and 100, got %g", c.ScrollMultiplier)
	}
	if c.Window.Width < 100 || c.Window.Width > 10000 || c.Window.Height < 100 || c.Window.Height > 10000 {
		return fmt.Errorf("config: window width/height must be between 100 and 10000, got %dx%d", c.Window.Width, c.Window.Height)
	}
	if c.Shell.WorkingDirectory != "" && strings.ContainsRune(c.Shell.WorkingDirectory, 0) {
		return fmt.Errorf("config: shell.working-directory contains NUL")
	}
	for key, value := range c.Env {
		if key == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, 0) {
			return fmt.Errorf("config: invalid env entry %q", key)
		}
	}
	switch c.Cursor.Style {
	case "block", "bar", "underline":
	default:
		return fmt.Errorf("config: cursor.style must be %q, %q or %q, got %q", "block", "bar", "underline", c.Cursor.Style)
	}
	if c.Theme.Name == "" && c.Theme.File == "" {
		return fmt.Errorf("config: theme.name or theme.file is required")
	}
	if c.Theme.Name != "" && c.Theme.File != "" {
		return fmt.Errorf("config: theme.name and theme.file are mutually exclusive")
	}
	if c.Theme.Name != "" {
		if _, ok := themes.Builtin(c.Theme.Name); !ok {
			return fmt.Errorf("config: unknown theme.name %q", c.Theme.Name)
		}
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
