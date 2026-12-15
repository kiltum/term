// Package config loads the terminal's TOML configuration.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/kiltum/term/internal/keybind"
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
	// DefaultPasteMaxBytes bounds one clipboard paste. Larger pastes are
	// truncated only after confirmation.
	DefaultPasteMaxBytes = 1 << 20
	// maxConfigPasteBytes is the largest configurable paste. The clipboard is
	// read into memory and sent through the PTY, so an unbounded value would
	// let one paste exhaust the process.
	maxConfigPasteBytes = 256 << 20
	// DefaultThemeName selects the built-in theme.
	DefaultThemeName = "default"
	// DefaultCursorStyle is the initial DECSCUSR style.
	DefaultCursorStyle = "block"
)

// Theme maps the terminal's default colors and 16-color palette.
type Theme struct {
	// Name selects an embedded theme by name. Empty when File is used.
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
	// Padding is the device-independent inset around the terminal grid.
	Padding int `toml:"padding"`
	// Opacity is the macOS window opacity, 0.1 to 1.0.
	Opacity float64 `toml:"opacity"`
	// QuitOnLastClose exits the process when the last window closes. When
	// false the app keeps running and a Dock click reopens a window; the quit
	// action (Cmd+Q) still exits.
	QuitOnLastClose bool `toml:"quit-on-last-close"`
	// AttachInPlace lets `term attach` run inside a pane replace that window's
	// session. When false it opens a new window instead.
	AttachInPlace bool `toml:"attach-in-place"`
}

// Background controls the window background image.
type Background struct {
	// Image is a PNG/JPEG/GIF path, resolved against the config directory.
	// Animated GIFs use their first frame.
	Image string `toml:"image"`
	// Fit is "cover" (default), "contain", "stretch" or "tile".
	Fit string `toml:"fit"`
	// Opacity is the image opacity, 0.0 to 1.0.
	Opacity float64 `toml:"opacity"`
}

// TabBar controls the tab strip's typography. Font family/file/index and size
// are independent of the terminal's main font settings.
type TabBar struct {
	// FontFamily is an installed family for tab labels. When both FontFamily
	// and FontFile are empty, the terminal font is inherited.
	FontFamily string `toml:"font-family"`
	// FontFile is a font file path for tab labels and overrides FontFamily.
	FontFile string `toml:"font-file"`
	// FontIndex selects a face in a .ttc/.otc collection.
	FontIndex int `toml:"font-index"`
	// FontSize is the label size in sp. Zero derives it from the tab bar
	// height.
	FontSize int `toml:"font-size"`
	// Width is "fit" (default; height-derived cap) or "fill" (equal share of
	// the strip, optionally capped by MaxWidth).
	Width string `toml:"width"`
	// MaxWidth is the maximum tab width in dp. Zero uses the mode's default;
	// "fit" uses the height-derived cap.
	MaxWidth int `toml:"max-width"`
	// DelimiterSize is the width of the vertical border between tabs in dp.
	// Zero hides the borders.
	DelimiterSize int `toml:"delimiter-size"`
	// Colors overrides the tab strip colors.
	Colors TabBarColors `toml:"colors"`
}

// Broadcast controls the frame drawn around a window while broadcast input
// is active.
type Broadcast struct {
	// Color is the frame color (#RRGGBB or rgb:). Empty uses red.
	Color string `toml:"color"`
	// Width is the frame width in dp. Zero hides the frame; the window title
	// still shows [broadcast].
	Width int `toml:"width"`
}

// TabBarColors overrides the tab strip's default colors. Empty values follow
// the terminal theme and selection accent.
type TabBarColors struct {
	Foreground       string `toml:"foreground"`
	Background       string `toml:"background"`
	ActiveBackground string `toml:"active-background"`
	Accent           string `toml:"accent"`
	// Delimiter is the vertical border color between tabs. Empty derives it
	// from the foreground and background.
	Delimiter string `toml:"delimiter"`
}

// Shell selects the program started in the terminal.
type Shell struct {
	// Program is the shell executable. Empty uses $SHELL (or /bin/sh); -e
	// overrides the whole shell configuration.
	Program string   `toml:"program"`
	Args    []string `toml:"args"`
	// WorkingDirectory starts the shell here; empty uses the launch directory (home when launched as an app).
	WorkingDirectory string `toml:"working-directory"`
}

// Cursor controls the initial cursor appearance. Applications can override it
// with DECSCUSR.
type Cursor struct {
	// Style is "block", "bar" or "underline".
	Style string `toml:"style"`
	Blink bool   `toml:"blink"`
	// LayoutColors maps a macOS keyboard input-source id (for example
	// "com.apple.keylayout.US") to the cursor color used while that layout is
	// active. Run "term input-source" to see the active id. An application
	// that sets its own cursor color (OSC 12) still wins.
	LayoutColors map[string]string `toml:"layout-colors"`
}

// Selection controls selection behavior.
type Selection struct {
	// CopyOnSelect copies a completed mouse selection automatically.
	CopyOnSelect bool `toml:"copy-on-select"`
	// ClearOnCopy clears the selection after Cmd+C.
	ClearOnCopy bool `toml:"clear-on-copy"`
	// WordChars lists extra runes treated as part of a word by double-click
	// selection, in addition to letters, digits, underscore and non-ASCII
	// non-space cells.
	WordChars string `toml:"word-chars"`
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

// Bell controls bell feedback. BEL can play a sound, flash the window, both or
// neither; a visual bell is the muted option for users who do not want audio.
type Bell struct {
	// Sound plays the system alert, rate-limited.
	Sound bool `toml:"sound"`
	// Visual flashes the window content briefly, rate-limited.
	Visual bool `toml:"visual"`
}

// Paste controls paste safety.
type Paste struct {
	// Warn warns before sending pastes that contain newlines or control
	// characters.
	Warn bool `toml:"warn"`
	// MaxBytes bounds one paste. A clipboard larger than this is truncated to
	// the limit only after a confirmation.
	MaxBytes int `toml:"max-bytes"`
}

// Search controls the find bar's initial case mode.
type Search struct {
	// Case is "insensitive" (the default), "sensitive" or the legacy "smart";
	// the find bar toggles case at runtime and treats smart as insensitive.
	Case string `toml:"case"`
}

// Reload controls automatic configuration reloading.
type Reload struct {
	// Watch re-reads config.toml when it changes on disk and applies the
	// validated result to every window. A read or validation failure leaves the
	// old configuration live.
	Watch bool `toml:"watch"`
}

// Config is the resolved user configuration.
type Config struct {
	// FontFamily is an installed font family name; empty uses built-in Go Mono.
	FontFamily string `toml:"font-family"`
	// FontFile is a font file path and overrides FontFamily.
	FontFile string `toml:"font-file"`
	// FontIndex selects a face inside a .ttc/.otc collection.
	FontIndex int `toml:"font-index"`
	// FontFamilyBold/FontFamilyItalic/FontFamilyBoldItalic select installed
	// families for styled text. Empty tries the primary family's corresponding
	// face; if that is missing, styled text uses the primary face (bold is
	// synthesized with a second pass, italic is left upright).
	FontFamilyBold       string `toml:"font-family-bold"`
	FontFamilyItalic     string `toml:"font-family-italic"`
	FontFamilyBoldItalic string `toml:"font-family-bold-italic"`
	// FontFallback enables the platform's default fallback fonts for glyphs
	// the primary font lacks.
	FontFallback bool `toml:"font-fallback"`
	// FontLigatures shapes printable ASCII runs so font ligatures (Fira Code,
	// JetBrains Mono) render. Off by default.
	FontLigatures bool `toml:"font-ligatures"`
	// FontOSC50 allows applications to change the font with OSC 50. Off by
	// default because it is a UI-spoofing vector.
	FontOSC50 bool `toml:"font-osc50"`
	// FallbackFonts lists extra installed families tried before the platform
	// default list, in order.
	FallbackFonts []string `toml:"fallback-fonts"`
	// EmojiFont selects a specific color emoji family; empty uses the system
	// emoji font.
	EmojiFont string `toml:"emoji-font"`
	// FontSize is the font size in sp.
	FontSize int `toml:"font-size"`
	// LineHeight multiplies the font's natural line height.
	LineHeight float64 `toml:"line-height"`
	// Scrollback is the number of retained lines.
	Scrollback int `toml:"scrollback"`
	// ScrollMultiplier is the number of lines scrolled per wheel notch when the
	// application does not receive mouse reports.
	ScrollMultiplier float64 `toml:"scroll-multiplier"`

	Window     Window            `toml:"window"`
	Background Background        `toml:"background"`
	TabBar     TabBar            `toml:"tabbar"`
	Broadcast  Broadcast         `toml:"broadcast"`
	Shell      Shell             `toml:"shell"`
	Env        map[string]string `toml:"env"`
	// Keybindings is the resolved key-spec -> action table. In TOML the
	// [keybindings] section is action-first: paste = "cmd+v", or an array of
	// key specs per action. Each action replaces its previous bindings; "none"
	// unbinds the action.
	Keybindings   map[string]any `toml:"keybindings"`
	Theme         Theme          `toml:"theme"`
	Cursor        Cursor         `toml:"cursor"`
	Clipboard     Clipboard      `toml:"clipboard"`
	Notifications Notifications  `toml:"notifications"`
	Bell          Bell           `toml:"bell"`
	Paste         Paste          `toml:"paste"`
	Selection     Selection      `toml:"selection"`
	Search        Search         `toml:"search"`
	Reload        Reload         `toml:"reload"`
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
		FontFallback:     true,
		FontOSC50:        true,
		FallbackFonts:    []string{},
		LineHeight:       DefaultLineHeight,
		Scrollback:       DefaultScrollback,
		ScrollMultiplier: DefaultScrollMultiplier,
		Window: Window{
			Title:           "term",
			Width:           DefaultWindowWidth,
			Height:          DefaultWindowHeight,
			Padding:         0,
			Opacity:         1,
			QuitOnLastClose: true,
			AttachInPlace:   true,
		},
		Background:  Background{Fit: "cover", Opacity: 1},
		Shell:       Shell{Args: []string{}},
		Env:         map[string]string{},
		Keybindings: defaultKeybindings(),
		Theme: Theme{
			Name:       DefaultThemeName,
			Foreground: "#e5e5e5",
			Background: "#1a1a1a",
			Cursor:     "#e5e5e5",
			Selection:  "#3b82f6",
			Palette:    palette,
		},
		TabBar:    TabBar{Width: "fit", DelimiterSize: 1},
		Broadcast: Broadcast{Color: "#ff0000", Width: 2},
		Cursor:    Cursor{Style: DefaultCursorStyle, Blink: false},
		Clipboard: Clipboard{
			OSC52: policy.PolicyAsk,
		},
		Notifications: Notifications{Enabled: true},
		Bell:          Bell{Sound: true},
		Paste:         Paste{Warn: true, MaxBytes: DefaultPasteMaxBytes},
		Selection:     Selection{},
		Search:        Search{Case: "insensitive"},
		Reload:        Reload{Watch: true},
	}
}

// configDir returns the per-user directory for config.toml and local themes.
// It follows the XDG convention: $XDG_CONFIG_HOME/term when that variable is an
// absolute path, otherwise ~/.config/term. On macOS this deliberately differs
// from os.UserConfigDir (Application Support) so term behaves like Ghostty,
// kitty and other CLI tools.
func configDir() string {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" && filepath.IsAbs(xdg) {
		return filepath.Join(xdg, "term")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".config", "term")
	}
	// A platform without HOME still gets a writable user config directory.
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "term")
	}
	return ""
}

// DefaultPath returns the per-user config path.
func DefaultPath() string {
	dir := configDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "config.toml")
}

// legacyDefaultPath is the pre-XDG location used by earlier releases. It is
// read only when the new default config does not exist, so upgrading does not
// silently lose an existing configuration.
func legacyDefaultPath() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		return ""
	}
	path := filepath.Join(dir, "term", "config.toml")
	if path == DefaultPath() {
		return ""
	}
	return path
}

// ResolvePath returns the file Load reads for path: the explicit path, the
// default user path, or the legacy Application Support path when the default
// does not exist yet. It returns "" when no user config path is available.
func ResolvePath(path string) string {
	if path != "" {
		return path
	}
	def := DefaultPath()
	if def == "" {
		return ""
	}
	if _, err := os.Stat(def); err == nil {
		return def
	}
	if legacy := legacyDefaultPath(); legacy != "" {
		if _, err := os.Stat(legacy); err == nil {
			return legacy
		}
	}
	return def
}

// Load reads path. An empty path means the default user path (or the legacy
// Application Support location when the new config does not exist yet), and a
// missing default file yields the built-in defaults. An explicit missing path
// is an error.
func Load(path string) (Config, error) { return load(path, "") }

// LoadWithTheme is Load with a command-line theme override: a built-in or
// theme-directory name, or a theme file path. It replaces theme.name and
// theme.file for this process; explicit color overrides in the file still
// apply. An empty theme is identical to Load.
func LoadWithTheme(path, theme string) (Config, error) { return load(path, theme) }

func load(path, theme string) (Config, error) {
	if path == "" {
		path = DefaultPath()
		if path == "" {
			return defaultWithTheme(theme)
		}
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			if legacy := legacyDefaultPath(); legacy != "" {
				if legacyData, legacyErr := os.ReadFile(legacy); legacyErr == nil {
					cfg, perr := parse(legacyData, filepath.Dir(legacy), theme)
					if perr != nil {
						return Config{}, withPath(legacy, perr)
					}
					return cfg, nil
				}
			}
			return defaultWithTheme(theme)
		}
		if err != nil {
			return Config{}, withPath(path, err)
		}
		cfg, err := parse(data, filepath.Dir(path), theme)
		if err != nil {
			return Config{}, withPath(path, err)
		}
		return cfg, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, withPath(path, err)
	}
	cfg, err := parse(data, filepath.Dir(path), theme)
	if err != nil {
		return Config{}, withPath(path, err)
	}
	return cfg, nil
}

// defaultWithTheme returns the built-in defaults with a command-line theme
// override applied. A machine with no config file must still honour -theme.
func defaultWithTheme(theme string) (Config, error) {
	cfg := Default()
	if theme == "" {
		return cfg, nil
	}
	if err := applyTheme(&cfg, nil, "", theme); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// withPath names the file a config error came from. parse prefixes its errors
// with "config: "; this replaces that prefix with the path instead of
// repeating both.
func withPath(path string, err error) error {
	if path == "" {
		return err
	}
	if strings.HasPrefix(err.Error(), "-theme") {
		// A command-line theme error is not a problem with the config file.
		return err
	}
	var pe *os.PathError
	if errors.As(err, &pe) {
		return fmt.Errorf("config %s: %w", path, pe.Err)
	}
	if rest, ok := strings.CutPrefix(err.Error(), "config: "); ok {
		return fmt.Errorf("config %s: %s", path, rest)
	}
	return fmt.Errorf("config %s: %w", path, err)
}

// Parse decodes TOML over the built-in defaults. Relative theme paths are
// resolved against the current directory; Load resolves them against the
// config file's directory instead.
func Parse(data []byte) (Config, error) { return parse(data, "", "") }

func parse(data []byte, baseDir, theme string) (Config, error) {
	cfg := Default()
	dec := toml.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("config: %w", describeTOMLError(err))
	}
	if err := applyKeybindings(&cfg, data); err != nil {
		return Config{}, err
	}
	if cfg.Background.Image != "" && !filepath.IsAbs(cfg.Background.Image) && baseDir != "" {
		cfg.Background.Image = filepath.Join(baseDir, cfg.Background.Image)
	}
	if cfg.Background.Image != "" {
		if abs, err := filepath.Abs(cfg.Background.Image); err == nil {
			cfg.Background.Image = abs
		}
	}
	if err := applyTheme(&cfg, data, baseDir, theme); err != nil {
		return Config{}, err
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// describeTOMLError adds the source position go-toml's Error() omits, plus the
// highlighted line context. Unknown fields are listed with their own
// positions.
func describeTOMLError(err error) error {
	// Check the strict error before DecodeError: it unwraps to the individual
	// field errors, and only the outer value carries every missing field.
	var se *toml.StrictMissingError
	if errors.As(err, &se) {
		parts := make([]string, 0, len(se.Errors))
		for i := range se.Errors {
			e := &se.Errors[i]
			line, column := e.Position()
			key := strings.Join(e.Key(), ".")
			if key == "" {
				key = "unknown"
			}
			parts = append(parts, fmt.Sprintf("line %d, column %d: unknown field %q", line, column, key))
		}
		if len(parts) > 0 {
			return errors.New(strings.Join(parts, "; "))
		}
	}
	var de *toml.DecodeError
	if errors.As(err, &de) {
		line, column := de.Position()
		msg := strings.TrimPrefix(de.Error(), "toml: ")
		if snippet := de.String(); snippet != "" {
			return fmt.Errorf("line %d, column %d: %s\n%s", line, column, msg, snippet)
		}
		return fmt.Errorf("line %d, column %d: %s", line, column, msg)
	}
	return err
}

// resolveThemeOverride turns a -theme value into a base theme. A name matches
// the embedded catalogue first, then theme directories; otherwise the value is
// tried as a theme file path.
func resolveThemeOverride(spec, baseDir string) (themes.Theme, string, string, error) {
	if clean, err := themes.CleanName(spec); err == nil {
		if t, err := themes.LoadBuiltin(clean); err == nil {
			return t, t.Name, "", nil
		} else if !errors.Is(err, themes.ErrUnknownTheme) {
			return themes.Theme{}, "", "", fmt.Errorf("-theme %q: %w", spec, err)
		}
		if path, found, err := findThemeFile(clean, baseDir); err == nil && found {
			if abs, absErr := filepath.Abs(path); absErr == nil {
				path = abs
			}
			t, loadErr := themes.LoadFile(path)
			if loadErr != nil {
				return themes.Theme{}, "", "", fmt.Errorf("-theme %q: %w", path, loadErr)
			}
			return t, "", path, nil
		}
	}
	if t, err := themes.LoadFile(spec); err == nil {
		path := spec
		if abs, absErr := filepath.Abs(path); absErr == nil {
			path = abs
		}
		return t, "", path, nil
	}
	return themes.Theme{}, "", "", fmt.Errorf(
		"-theme %q is not a known theme (run `term -list-themes`; names are also searched in theme directories, and the value may be a theme file path)", spec)
}

// defaultKeybindings converts the keybind package defaults into the resolved
// key-spec -> action representation stored on Config.
func defaultKeybindings() map[string]any {
	defaults := keybind.Defaults()
	table := make(map[string]any, len(defaults))
	for spec, action := range defaults {
		table[spec] = action
	}
	return table
}

// BindingTable converts the resolved key-spec -> action map for the keybind
// package and the UI.
func (c Config) BindingTable() (map[string]string, error) {
	table := make(map[string]string, len(c.Keybindings))
	for spec, raw := range c.Keybindings {
		action, ok := raw.(string)
		if !ok {
			return nil, fmt.Errorf("config: keybindings: binding for %q is not an action string", spec)
		}
		table[spec] = action
	}
	return table, nil
}

// bindingSpecs reads one action-first keybinding value: a key spec string, an
// array of key specs, or the string "none" to unbind the action.
func bindingSpecs(raw any) (specs []string, unbind bool, err error) {
	switch value := raw.(type) {
	case string:
		if strings.EqualFold(strings.TrimSpace(value), string(keybind.ActionNone)) {
			return nil, true, nil
		}
		return []string{value}, false, nil
	case []string:
		specs = value
	case []any:
		for _, item := range value {
			spec, ok := item.(string)
			if !ok {
				return nil, false, fmt.Errorf("key spec must be a string")
			}
			specs = append(specs, spec)
		}
	default:
		return nil, false, fmt.Errorf("value must be a key spec string or an array of key specs")
	}
	if len(specs) == 0 {
		return nil, false, fmt.Errorf("value must name at least one key")
	}
	for _, spec := range specs {
		if strings.EqualFold(strings.TrimSpace(spec), string(keybind.ActionNone)) {
			return nil, false, fmt.Errorf("%q is only valid as the whole value", keybind.ActionNone)
		}
	}
	return specs, false, nil
}

// applyKeybindings merges the user's action-first [keybindings] table over the
// defaults. Each action replaces all its previous keys, and "none" removes the
// action. Different actions may not claim the same key.
//
// The merge runs in two phases so the result does not depend on the order TOML
// happens to present actions in: first every mentioned action is cleared of
// its old default and user bindings, then all new key specs are added and
// conflicts are checked against that final table. This makes swaps
// (copy = "cmd+v", paste = "cmd+c") and unbind-then-claim work.
func applyKeybindings(cfg *Config, data []byte) error {
	effective := keybind.Defaults()
	var tree map[string]any
	if err := toml.Unmarshal(data, &tree); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	raw, _ := tree["keybindings"].(map[string]any)

	type update struct {
		name   string
		action keybind.Action
		specs  []string
		unbind bool
	}
	names := make([]string, 0, len(raw))
	for action := range raw {
		names = append(names, action)
	}
	sort.Strings(names)
	updates := make([]update, 0, len(names))
	seenActions := make(map[keybind.Action]string, len(names))
	for _, name := range names {
		action, err := keybind.ParseAction(name)
		if err != nil {
			return fmt.Errorf("config: keybindings %q: %w", name, err)
		}
		if action == keybind.ActionNone {
			return fmt.Errorf("config: keybindings: %q is not an action to bind", name)
		}
		// TOML keys are case-sensitive, so "copy" and "Copy" or
		// "search_next" and "search-next" can name the same action twice.
		if prev, ok := seenActions[action]; ok {
			return fmt.Errorf("config: keybindings: %q and %q both name action %q", prev, name, action)
		}
		seenActions[action] = name
		specs, unbind, err := bindingSpecs(raw[name])
		if err != nil {
			return fmt.Errorf("config: keybindings %q: %w", name, err)
		}
		updates = append(updates, update{name: name, action: action, specs: specs, unbind: unbind})
	}

	// Phase 1: release every key held by an action mentioned in the config.
	for _, u := range updates {
		for spec, bound := range effective {
			if bound == string(u.action) {
				delete(effective, spec)
			}
		}
	}

	// Phase 2: claim keys for the new bindings and check the final table.
	for _, u := range updates {
		if u.unbind {
			continue
		}
		for _, spec := range u.specs {
			if existing, ok := effective[spec]; ok && existing != string(u.action) {
				return fmt.Errorf("config: keybindings %q: key %q is already bound to %q", u.name, spec, existing)
			}
			effective[spec] = string(u.action)
		}
	}
	if _, err := keybind.ParseTable(effective); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	table := make(map[string]any, len(effective))
	for spec, action := range effective {
		table[spec] = action
	}
	cfg.Keybindings = table
	return nil
}

// findThemeFile looks for a theme file named after a non-built-in theme in the
// config's themes directory and the user's themes directory. The name is
// validated so a selector cannot escape those directories.
func findThemeFile(name, baseDir string) (string, bool, error) {
	clean, err := themes.CleanName(name)
	if err != nil {
		return "", false, err
	}
	name = clean
	var dirs []string
	add := func(dir string) {
		if dir == "" {
			return
		}
		for _, existing := range dirs {
			if existing == dir {
				return
			}
		}
		dirs = append(dirs, dir)
	}
	add(filepath.Join(baseDir, "themes"))
	if def := DefaultPath(); def != "" {
		add(filepath.Join(filepath.Dir(def), "themes"))
	}
	exts := []string{"", ".conf", ".toml", ".yaml", ".yml", ".itermcolors", ".terminal"}
	for _, dir := range dirs {
		for _, ext := range exts {
			path := filepath.Join(dir, name+ext)
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				return path, true, nil
			}
			lower := filepath.Join(dir, strings.ToLower(name)+ext)
			if lower != path {
				if info, err := os.Stat(lower); err == nil && info.Mode().IsRegular() {
					return lower, true, nil
				}
			}
		}
	}
	return "", false, nil
}

// applyTheme selects the named built-in theme or loads the theme file, then
// overlays the color keys the user wrote explicitly.
func applyTheme(cfg *Config, data []byte, baseDir, override string) error {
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
	if override != "" {
		t, name, file, err := resolveThemeOverride(override, baseDir)
		if err != nil {
			return err
		}
		base = t
		decoded.Name = name
		decoded.File = file
	} else {
		switch {
		case fileSet:
			path := decoded.File
			if !filepath.IsAbs(path) && baseDir != "" {
				path = filepath.Join(baseDir, path)
			}
			if abs, absErr := filepath.Abs(path); absErr == nil {
				path = abs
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
			clean, err := themes.CleanName(name)
			if err != nil {
				return fmt.Errorf("config: theme.name %q: %w", name, err)
			}
			name = clean
			t, err := themes.LoadBuiltin(name)
			if err != nil {
				// Only an unknown name may fall back to a theme file; a corrupt
				// embedded theme is a real error and must not be masked by a
				// directory search.
				if !errors.Is(err, themes.ErrUnknownTheme) {
					return fmt.Errorf("config: theme.name %q: %w", name, err)
				}
				path, found, findErr := findThemeFile(name, baseDir)
				if findErr != nil {
					return fmt.Errorf("config: theme.name %q: %w", name, findErr)
				}
				if !found {
					return fmt.Errorf("config: unknown theme.name %q (run `term -list-themes` for the embedded catalogue; also searched theme directories)", name)
				}
				if abs, absErr := filepath.Abs(path); absErr == nil {
					path = abs
				}
				loaded, err := themes.LoadFile(path)
				if err != nil {
					return fmt.Errorf("config: theme %q: %w", path, err)
				}
				base = loaded
				decoded.Name = ""
				decoded.File = path
				break
			}
			base = t
			decoded.Name = t.Name
		default:
			t, err := themes.LoadBuiltin(DefaultThemeName)
			if err != nil {
				return fmt.Errorf("config: built-in theme %q: %w", DefaultThemeName, err)
			}
			base = t
			decoded.Name = DefaultThemeName
		}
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
	// font-family is ignored when font-file is set, so family+file+index is a
	// valid combination; only an index without any file is meaningless.
	if c.FontFile == "" && c.FontIndex != 0 {
		return fmt.Errorf("config: font-index only applies with font-file")
	}
	if c.TabBar.FontSize != 0 && (c.TabBar.FontSize < 6 || c.TabBar.FontSize > 200) {
		return fmt.Errorf("config: tabbar.font-size must be 0 or between 6 and 200, got %d", c.TabBar.FontSize)
	}
	if c.TabBar.Width != "fit" && c.TabBar.Width != "fill" {
		return fmt.Errorf("config: tabbar.width must be \"fit\" or \"fill\", got %q", c.TabBar.Width)
	}
	if c.TabBar.MaxWidth < 0 || c.TabBar.MaxWidth > 4096 {
		return fmt.Errorf("config: tabbar.max-width must be 0..4096 dp, got %d", c.TabBar.MaxWidth)
	}
	if c.TabBar.DelimiterSize < 0 || c.TabBar.DelimiterSize > 32 {
		return fmt.Errorf("config: tabbar.delimiter-size must be 0..32 dp, got %d", c.TabBar.DelimiterSize)
	}
	if c.Broadcast.Width < 0 || c.Broadcast.Width > 32 {
		return fmt.Errorf("config: broadcast.width must be 0..32 dp, got %d", c.Broadcast.Width)
	}
	if c.TabBar.FontIndex < 0 || c.TabBar.FontIndex > 1000 {
		return fmt.Errorf("config: tabbar.font-index must be between 0 and 1000, got %d", c.TabBar.FontIndex)
	}
	if c.TabBar.FontFile == "" && c.TabBar.FontIndex != 0 {
		return fmt.Errorf("config: tabbar.font-index only applies with tabbar.font-file")
	}
	if len(c.FallbackFonts) > 16 {
		return fmt.Errorf("config: fallback-fonts supports at most 16 families, got %d", len(c.FallbackFonts))
	}
	for _, family := range c.FallbackFonts {
		if strings.TrimSpace(family) == "" || strings.ContainsRune(family, 0) {
			return fmt.Errorf("config: fallback-fonts contains an empty or invalid family")
		}
	}
	if strings.ContainsRune(c.EmojiFont, 0) {
		return fmt.Errorf("config: emoji-font contains NUL")
	}
	for name, family := range map[string]string{
		"font-family-bold":        c.FontFamilyBold,
		"font-family-italic":      c.FontFamilyItalic,
		"font-family-bold-italic": c.FontFamilyBoldItalic,
	} {
		if strings.ContainsRune(family, 0) {
			return fmt.Errorf("config: %s contains NUL", name)
		}
	}
	if math.IsNaN(c.LineHeight) || math.IsInf(c.LineHeight, 0) ||
		c.LineHeight < 0.5 || c.LineHeight > 3 {
		return fmt.Errorf("config: line-height must be a finite number between 0.5 and 3, got %g", c.LineHeight)
	}
	if c.Scrollback < 0 || c.Scrollback > 100_000 {
		// Lines hold full cells (~44 B each), so the cap is memory-honest: at
		// 100k lines a 200-column pane retains roughly 900 MB in the worker.
		return fmt.Errorf("config: scrollback must be between 0 and 100000, got %d", c.Scrollback)
	}
	if math.IsNaN(c.ScrollMultiplier) || math.IsInf(c.ScrollMultiplier, 0) ||
		c.ScrollMultiplier < 0.1 || c.ScrollMultiplier > 100 {
		return fmt.Errorf("config: scroll-multiplier must be a finite number between 0.1 and 100, got %g", c.ScrollMultiplier)
	}
	if c.Window.Width < 100 || c.Window.Width > 10000 || c.Window.Height < 100 || c.Window.Height > 10000 {
		return fmt.Errorf("config: window width/height must be between 100 and 10000, got %dx%d", c.Window.Width, c.Window.Height)
	}
	if c.Window.Padding < 0 || c.Window.Padding > 500 {
		return fmt.Errorf("config: window.padding must be between 0 and 500, got %d", c.Window.Padding)
	}
	if math.IsNaN(c.Window.Opacity) || math.IsInf(c.Window.Opacity, 0) ||
		c.Window.Opacity < 0.1 || c.Window.Opacity > 1 {
		return fmt.Errorf("config: window.opacity must be a finite number between 0.1 and 1, got %g", c.Window.Opacity)
	}
	switch c.Background.Fit {
	case "cover", "contain", "stretch", "tile":
	default:
		return fmt.Errorf("config: background.fit must be cover, contain, stretch or tile, got %q", c.Background.Fit)
	}
	if math.IsNaN(c.Background.Opacity) || math.IsInf(c.Background.Opacity, 0) ||
		c.Background.Opacity < 0 || c.Background.Opacity > 1 {
		return fmt.Errorf("config: background.opacity must be a finite number between 0 and 1, got %g", c.Background.Opacity)
	}
	if c.Background.Image != "" {
		if strings.ContainsRune(c.Background.Image, 0) {
			return fmt.Errorf("config: background.image contains NUL")
		}
		if _, err := os.Stat(c.Background.Image); err != nil {
			return fmt.Errorf("config: background.image %q: %w", c.Background.Image, err)
		}
	}
	if c.Paste.MaxBytes < 1024 || c.Paste.MaxBytes > maxConfigPasteBytes {
		return fmt.Errorf("config: paste.max-bytes must be between 1024 and %d, got %d",
			maxConfigPasteBytes, c.Paste.MaxBytes)
	}
	if c.Shell.WorkingDirectory != "" && strings.ContainsRune(c.Shell.WorkingDirectory, 0) {
		return fmt.Errorf("config: shell.working-directory contains NUL")
	}
	table, err := c.BindingTable()
	if err != nil {
		return err
	}
	if _, err := keybind.ParseTable(table); err != nil {
		return fmt.Errorf("config: %w", err)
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
	if len(c.Cursor.LayoutColors) > 64 {
		return fmt.Errorf("config: cursor.layout-colors is limited to 64 entries")
	}
	for id, spec := range c.Cursor.LayoutColors {
		if strings.TrimSpace(id) == "" {
			return fmt.Errorf("config: cursor.layout-colors has an empty input-source id")
		}
		if _, ok := vt.ParseColor(spec); !ok {
			return fmt.Errorf("config: cursor.layout-colors[%q]: invalid color %q", id, spec)
		}
	}
	if len([]rune(c.Selection.WordChars)) > 64 {
		return fmt.Errorf("config: selection.word-chars is limited to 64 runes")
	}
	for _, r := range c.Selection.WordChars {
		if r == 0 || r < 0x20 || r == 0x7f {
			return fmt.Errorf("config: selection.word-chars must not contain control characters")
		}
	}
	switch c.Search.Case {
	case "smart", "sensitive", "insensitive":
	default:
		return fmt.Errorf("config: search.case must be %q, %q or %q, got %q", "smart", "sensitive", "insensitive", c.Search.Case)
	}
	if c.Theme.Name == "" && c.Theme.File == "" {
		return fmt.Errorf("config: theme.name or theme.file is required")
	}
	if c.Theme.Name != "" && c.Theme.File != "" {
		return fmt.Errorf("config: theme.name and theme.file are mutually exclusive")
	}
	if c.Theme.Name != "" {
		if _, err := themes.LoadBuiltin(c.Theme.Name); err != nil {
			if errors.Is(err, themes.ErrUnknownTheme) {
				return fmt.Errorf("config: unknown theme.name %q (run `term -list-themes`)", c.Theme.Name)
			}
			return fmt.Errorf("config: theme.name %q: %w", c.Theme.Name, err)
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
		{"broadcast.color", c.Broadcast.Color},
		{"tabbar.colors.foreground", c.TabBar.Colors.Foreground},
		{"tabbar.colors.background", c.TabBar.Colors.Background},
		{"tabbar.colors.active-background", c.TabBar.Colors.ActiveBackground},
		{"tabbar.colors.accent", c.TabBar.Colors.Accent},
		{"tabbar.colors.delimiter", c.TabBar.Colors.Delimiter},
	} {
		if (strings.HasPrefix(spec.name, "tabbar.") || spec.name == "broadcast.color") && spec.value == "" {
			continue
		}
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
