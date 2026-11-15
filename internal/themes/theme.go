// Package themes imports terminal color themes from the file formats used by
// kitty, Ghostty, YAML theme collections, iTerm2 and Apple Terminal, and
// provides a small set of built-in themes.
//
// Imported colors are always normalized to lowercase "#rrggbb". Alpha colors
// and values that are not colors are rejected with an error that names the
// source key.
package themes

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// maxFileSize bounds how much of a theme file is read. Theme files are tiny;
// the cap keeps malformed or hostile input from consuming arbitrary memory.
const maxFileSize = 4 << 20 // 4 MiB

// Theme is a resolved terminal color theme. Every color is a lowercase
// "#rrggbb" string.
type Theme struct {
	Name       string
	Foreground string
	Background string
	Cursor     string
	Selection  string
	Palette    [16]string
}

var defaultPalette = [16]string{
	"#000000", "#cd0000", "#00cd00", "#cdcd00",
	"#0000ee", "#cd00cd", "#00cdcd", "#e5e5e5",
	"#7f7f7f", "#ff0000", "#00ff00", "#ffff00",
	"#5c5cff", "#ff00ff", "#00ffff", "#ffffff",
}

// defaultTheme mirrors the terminal configuration defaults.
func defaultTheme(name string) Theme {
	return Theme{
		Name:       name,
		Foreground: "#e5e5e5",
		Background: "#1a1a1a",
		Cursor:     "#e5e5e5",
		Selection:  "#3b82f6",
		Palette:    defaultPalette,
	}
}

var builtins = map[string]Theme{
	"default": defaultTheme("default"),
	"apprentice": {
		Name:       "apprentice",
		Foreground: "#bcbcbc",
		Background: "#262626",
		Cursor:     "#bcbcbc",
		Selection:  "#87afd7",
		Palette: [16]string{
			"#1c1c1c", "#af5f5f", "#5f875f", "#87875f",
			"#5f87af", "#5f5f87", "#5f8787", "#6c6c6c",
			"#444444", "#ff8700", "#87af87", "#ffffaf",
			"#87afd7", "#8787af", "#5fafaf", "#ffffff",
		},
	},
}

// Builtin returns an embedded or hand-written built-in theme by name. Names
// are case-insensitive and surrounding whitespace is ignored. The embedded
// collection is selected by its Ghostty theme names, for example "Rose Pine
// Moon"; "default" and "apprentice" remain hand-written.
//
// Builtin discards the error; use LoadBuiltin when the reason matters (for
// example to distinguish an unknown name from a corrupt embedded theme).
func Builtin(name string) (Theme, bool) {
	theme, err := LoadBuiltin(name)
	return theme, err == nil
}

// CleanName trims a theme name and rejects names that could escape a theme
// directory. The catalogue lookup itself is map-based, but callers also use
// names to find files, so "." and ".." components and path separators are not
// valid theme names.
func CleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("empty theme name")
	}
	if strings.ContainsAny(name, "/\\") || name == "." || name == ".." || strings.Contains(name, "..") {
		return "", fmt.Errorf("invalid theme name %q: must not contain path separators or %q", name, "..")
	}
	return name, nil
}

// Names returns the sorted names of every selectable theme: the hand-written
// defaults plus the embedded Ghostty collection.
func Names() []string {
	names := make([]string, 0, len(builtins)+len(embeddedNames))
	for name := range builtins {
		names = append(names, name)
	}
	names = append(names, embeddedNames...)
	sort.Slice(names, func(i, j int) bool {
		a, b := strings.ToLower(names[i]), strings.ToLower(names[j])
		if a != b {
			return a < b
		}
		return names[i] < names[j]
	})
	return names
}

// LoadFile reads a theme file, detects its format by extension and content,
// and returns the imported theme. The path must name a regular file; theme
// files are data and may not be directories, devices or FIFOs.
func LoadFile(path string) (Theme, error) {
	// Stat before opening: opening a FIFO would block, and a directory or
	// device is never a theme file.
	info, err := os.Stat(path)
	if err != nil {
		return Theme{}, fmt.Errorf("themes: open %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return Theme{}, fmt.Errorf("themes: %s: not a regular file", path)
	}

	f, err := os.Open(path)
	if err != nil {
		return Theme{}, fmt.Errorf("themes: open %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()

	// Re-check the opened file in case the path was replaced between Stat and
	// Open.
	if opened, err := f.Stat(); err != nil {
		return Theme{}, fmt.Errorf("themes: stat %s: %w", path, err)
	} else if !opened.Mode().IsRegular() {
		return Theme{}, fmt.Errorf("themes: %s: not a regular file", path)
	}

	data, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil {
		return Theme{}, fmt.Errorf("themes: read %s: %w", path, err)
	}
	if len(data) > maxFileSize {
		return Theme{}, fmt.Errorf("themes: %s: file exceeds the %d-byte limit", path, maxFileSize)
	}
	if len(data) == 0 {
		return Theme{}, fmt.Errorf("themes: %s: empty file", path)
	}

	theme, err := parseContent(path, data)
	if err != nil {
		return Theme{}, fmt.Errorf("themes: %s: %w", path, err)
	}
	return theme, nil
}

// parseContent dispatches on the file extension and falls back to content
// sniffing for unknown extensions.
func parseContent(path string, data []byte) (Theme, error) {
	if bytes.HasPrefix(data, []byte("bplist00")) {
		return Theme{}, fmt.Errorf("unsupported theme format: binary property list (export the theme as XML)")
	}
	name := themeName(path)
	switch strings.ToLower(filepath.Ext(path)) {
	case ".conf":
		return parseKitty(data, name)
	case ".toml":
		return parseGhostty(data, name)
	case ".yaml", ".yml":
		return parseYAML(data, name)
	case ".itermcolors":
		return parseITerm(data, name)
	case ".terminal":
		return parseTerminal(data, name)
	}
	return sniffContent(data, name)
}

// themeName derives a theme name from a file path.
func themeName(path string) string {
	base := strings.TrimSpace(filepath.Base(path))
	lower := strings.ToLower(base)
	for _, ext := range []string{".itermcolors", ".terminal", ".toml", ".yaml", ".yml", ".conf"} {
		if strings.HasSuffix(lower, ext) {
			return strings.TrimSpace(base[:len(base)-len(ext)])
		}
	}
	if ext := filepath.Ext(base); ext != "" && ext != base {
		return strings.TrimSpace(base[:len(base)-len(ext)])
	}
	return base
}

// builder accumulates colors over the default theme so partial theme files
// remain usable.
type builder struct {
	theme Theme
}

func newBuilder(name string) *builder {
	return &builder{theme: defaultTheme(name)}
}

func (b *builder) setName(name string) {
	name = strings.TrimSpace(name)
	if name != "" {
		b.theme.Name = name
	}
}

func (b *builder) setColor(dst *string, key, raw string) error {
	c, err := normalizeColor(raw, key)
	if err != nil {
		return err
	}
	*dst = c
	return nil
}

func (b *builder) setPalette(index int, key, raw string) error {
	if index < 0 || index > 15 {
		return nil
	}
	c, err := normalizeColor(raw, key)
	if err != nil {
		return err
	}
	b.theme.Palette[index] = c
	return nil
}
