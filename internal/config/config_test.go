package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kiltum/term/internal/themes"
	"github.com/kiltum/term/vt"
)

func TestDefault(t *testing.T) {
	cfg := Default()
	if cfg.FontSize != DefaultFontSize || cfg.Scrollback != DefaultScrollback {
		t.Fatalf("defaults = %+v", cfg)
	}
	if len(cfg.Theme.Palette) != 16 {
		t.Fatalf("palette length = %d", len(cfg.Theme.Palette))
	}
	if cfg.Clipboard.OSC52 != "ask" {
		t.Fatalf("clipboard.osc52 = %q", cfg.Clipboard.OSC52)
	}
	if !cfg.Notifications.Enabled || !cfg.Bell.Sound || !cfg.Paste.Warn {
		t.Fatalf("safety defaults = %+v %+v %+v", cfg.Notifications, cfg.Bell, cfg.Paste)
	}
	if cfg.Paste.MaxBytes != DefaultPasteMaxBytes {
		t.Fatalf("paste.max-bytes default = %d", cfg.Paste.MaxBytes)
	}
	if !cfg.Window.QuitOnLastClose {
		t.Fatal("quit-on-last-close should default to true")
	}
	if !cfg.Window.AttachInPlace {
		t.Fatal("attach-in-place should default to true")
	}
	if cfg.Window.Padding != 0 || cfg.Window.Opacity != 1 {
		t.Fatalf("window padding/opacity defaults = %d/%g", cfg.Window.Padding, cfg.Window.Opacity)
	}
	if cfg.Broadcast.Color != "#ff0000" || cfg.Broadcast.Width != 2 {
		t.Fatalf("broadcast defaults = %+v", cfg.Broadcast)
	}
	if cfg.Background.Fit != "cover" || cfg.Background.Opacity != 1 {
		t.Fatalf("background defaults = %+v", cfg.Background)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestParseWindowPaddingOpacityAndBackground(t *testing.T) {
	dir := t.TempDir()
	imagePath := filepath.Join(dir, "wallpaper.png")
	if err := os.WriteFile(imagePath, []byte("not decoded here"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := parse([]byte(`
[window]
padding = 12
opacity = 0.85

[background]
image = "wallpaper.png"
fit = "contain"
opacity = 0.5
`), dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Window.Padding != 12 || cfg.Window.Opacity != 0.85 {
		t.Fatalf("window = %+v", cfg.Window)
	}
	if cfg.Background.Image != imagePath || cfg.Background.Fit != "contain" || cfg.Background.Opacity != 0.5 {
		t.Fatalf("background = %+v", cfg.Background)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}

	if _, err := parse([]byte("[background]\nfit = \"zoom\"\n"), "", ""); err == nil {
		t.Fatal("an unknown background fit was accepted")
	}
}

func TestParsePolicySections(t *testing.T) {
	data := []byte(`
[clipboard]
osc52 = "allow"

[notifications]
enabled = false

[bell]
sound = false

[paste]
warn = false
`)
	cfg, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Clipboard.OSC52 != "allow" {
		t.Fatalf("clipboard.osc52 = %q", cfg.Clipboard.OSC52)
	}
	if cfg.Notifications.Enabled || cfg.Bell.Sound || cfg.Paste.Warn {
		t.Fatalf("booleans not overridden: %+v %+v %+v", cfg.Notifications, cfg.Bell, cfg.Paste)
	}
}

func TestParsePasteLimitAndWindowLifecycle(t *testing.T) {
	cfg, err := Parse([]byte(`
[paste]
max-bytes = 8388608

[window]
quit-on-last-close = false
`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Paste.MaxBytes != 8<<20 {
		t.Fatalf("paste.max-bytes = %d", cfg.Paste.MaxBytes)
	}
	if cfg.Window.QuitOnLastClose {
		t.Fatal("window.quit-on-last-close was not disabled")
	}

	// The limit is bounded: neither an unbounded nor a tiny value is valid.
	for _, bad := range []int{0, 1023, maxConfigPasteBytes + 1} {
		cfg := Default()
		cfg.Paste.MaxBytes = bad
		if err := cfg.Validate(); err == nil {
			t.Fatalf("paste.max-bytes = %d was accepted", bad)
		}
	}
}

func TestFontFallbackValidation(t *testing.T) {
	cfg := Default()
	cfg.FallbackFonts = []string{"Menlo", "Arial Unicode MS"}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid fallback list: %v", err)
	}
	cfg.FallbackFonts = append(cfg.FallbackFonts, make([]string, 20)...)
	if err := cfg.Validate(); err == nil {
		t.Fatal("a fallback list over the cap was accepted")
	}
	cfg = Default()
	cfg.FallbackFonts = []string{" "}
	if err := cfg.Validate(); err == nil {
		t.Fatal("an empty fallback family was accepted")
	}
	cfg = Default()
	cfg.FontFallback = false
	cfg.FallbackFonts = nil
	cfg.EmojiFont = "Noto Color Emoji"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("disabling fallback failed validation: %v", err)
	}
	cfg.EmojiFont = "bad\x00font"
	if err := cfg.Validate(); err == nil {
		t.Fatal("an emoji font with NUL was accepted")
	}
}

func TestParsePartialPolicyKeepsDefaults(t *testing.T) {
	cfg, err := Parse([]byte("[clipboard]\nosc52 = \"deny\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Clipboard.OSC52 != "deny" {
		t.Fatalf("clipboard.osc52 = %q", cfg.Clipboard.OSC52)
	}
	if !cfg.Notifications.Enabled || !cfg.Bell.Sound || !cfg.Paste.Warn {
		t.Fatalf("defaults lost: %+v %+v %+v", cfg.Notifications, cfg.Bell, cfg.Paste)
	}
}

func TestParseOverrides(t *testing.T) {
	data := []byte(`
font-size = 18
scrollback = 500

[theme]
foreground = "#112233"
background = "#445566"
cursor = "#778899"
palette = [
  "#000000", "#010101", "#020202", "#030303",
  "#040404", "#050505", "#060606", "#070707",
  "#080808", "#090909", "#0a0a0a", "#0b0b0b",
  "#0c0c0c", "#0d0d0d", "#0e0e0e", "#0f0f0f",
]
`)
	cfg, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.FontSize != 18 || cfg.Scrollback != 500 {
		t.Fatalf("cfg = %+v", cfg)
	}
	if cfg.Theme.Foreground != "#112233" || cfg.Theme.Cursor != "#778899" {
		t.Fatalf("theme = %+v", cfg.Theme)
	}
	if cfg.Theme.Palette[15] != "#0f0f0f" {
		t.Fatalf("palette = %+v", cfg.Theme.Palette)
	}
}

func TestParsePartialThemeKeepsDefaults(t *testing.T) {
	cfg, err := Parse([]byte("[theme]\nforeground = \"#ffffff\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Theme.Background != Default().Theme.Background {
		t.Fatalf("background = %q", cfg.Theme.Background)
	}
	if len(cfg.Theme.Palette) != 16 {
		t.Fatalf("palette length = %d", len(cfg.Theme.Palette))
	}
}

func TestParseErrors(t *testing.T) {
	cases := map[string]string{
		"bad color":         "[theme]\nforeground = \"nope\"\n",
		"short palette":     "[theme]\npalette = [\"#000000\"]\n",
		"unknown key":       "wat = 1\n",
		"font too small":    "font-size = 2\n",
		"font too large":    "font-size = 500\n",
		"negative scroll":   "scrollback = -1\n",
		"bad osc52 policy":  "[clipboard]\nosc52 = \"maybe\"\n",
		"empty osc52":       "[clipboard]\nosc52 = \"\"\n",
		"clipboard read":    "[clipboard]\nread = true\n",
		"unknown ntf key":   "[notifications]\nvolume = 3\n",
		"unknown bell key":  "[bell]\ntheme = \"x\"\n",
		"pasted wrong type": "[paste]\nwarn = \"yes\"\n",
	}
	for name, data := range cases {
		if _, err := Parse([]byte(data)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestParseErrorHasPositionAndContext(t *testing.T) {
	_, err := Parse([]byte("font-size 12\n"))
	if err == nil {
		t.Fatal("expected a parse error")
	}
	msg := err.Error()
	for _, want := range []string{
		"line 1, column 11",
		"expected '=' after key",
		"1| font-size 12",
		"~",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error %q missing %q", msg, want)
		}
	}
}

func TestLoadErrorNamesFileAndLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("x = 1\ny = 2\nz\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(path)
	if err == nil {
		t.Fatal("expected a parse error")
	}
	msg := err.Error()
	for _, want := range []string{
		"config " + path + ": line 3, column 2",
		"expected '=' after key",
		"3| z",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error %q missing %q", msg, want)
		}
	}
}

func TestUnknownFieldHasPosition(t *testing.T) {
	_, err := Parse([]byte("wat = 1\n"))
	if err == nil {
		t.Fatal("expected an error")
	}
	if msg := err.Error(); !strings.Contains(msg, `line 1, column 1: unknown field "wat"`) {
		t.Fatalf("unknown-field error = %q", msg)
	}
}

func TestLoadMissingFileNamesPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.toml")
	_, err := Load(path)
	if err == nil {
		t.Fatal("expected an error")
	}
	if msg := err.Error(); !strings.Contains(msg, "config "+path+": no such file") {
		t.Fatalf("missing-file error = %q", msg)
	}
}

func TestLoadWithThemeOverride(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[theme]\nname = \"apprentice\"\nforeground = \"#010203\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadWithTheme(path, "default")
	if err != nil {
		t.Fatal(err)
	}
	def, err := themes.LoadBuiltin(DefaultThemeName)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Theme.Name != def.Name {
		t.Fatalf("theme name = %q, want %q", cfg.Theme.Name, def.Name)
	}
	if cfg.Theme.Background != def.Background {
		t.Fatalf("background = %q, want the base theme %q", cfg.Theme.Background, def.Background)
	}
	if cfg.Theme.Foreground != "#010203" {
		t.Fatalf("foreground override = %q, want the config override", cfg.Theme.Foreground)
	}
}

func TestLoadWithThemeFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[theme]\nname = \"default\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	spec := filepath.Join("..", "themes", "testdata", "kitty", "apprentice.conf")
	cfg, err := LoadWithTheme(path, spec)
	if err != nil {
		t.Fatal(err)
	}
	want, err := themes.LoadFile(spec)
	if err != nil {
		t.Fatal(err)
	}
	wantPath, err := filepath.Abs(spec)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Theme.File != wantPath || cfg.Theme.Name != "" {
		t.Fatalf("theme file = %q name = %q", cfg.Theme.File, cfg.Theme.Name)
	}
	if cfg.Theme.Background != want.Background || cfg.Theme.Foreground != want.Foreground {
		t.Fatalf("theme colors = %q/%q, want %q/%q", cfg.Theme.Foreground, cfg.Theme.Background, want.Foreground, want.Background)
	}
}

func TestLoadWithThemeWithoutConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	cfg, err := LoadWithTheme("", "apprentice")
	if err != nil {
		t.Fatal(err)
	}
	apprentice, err := themes.LoadBuiltin("apprentice")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Theme.Name != apprentice.Name || cfg.Theme.Background != apprentice.Background {
		t.Fatalf("theme = %q/%q, want apprentice", cfg.Theme.Name, cfg.Theme.Background)
	}
}

func TestLoadWithUnknownTheme(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(""), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := LoadWithTheme(path, "no-such-theme")
	if err == nil {
		t.Fatal("expected an error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "-theme") || !strings.Contains(msg, "-list-themes") {
		t.Fatalf("error = %q", msg)
	}
}

func TestApply(t *testing.T) {
	cfg := Default()
	cfg.Theme.Foreground = "#010203"
	cfg.Theme.Background = "#040506"
	cfg.Theme.Cursor = "#070809"
	cfg.Theme.Palette[1] = "#aabbcc"

	s := vt.New(10, 3)
	if err := cfg.Theme.Apply(s); err != nil {
		t.Fatal(err)
	}
	fg, bg, cursor := s.DefaultColors()
	if fg != vt.RGBColor(1, 2, 3) || bg != vt.RGBColor(4, 5, 6) || cursor != vt.RGBColor(7, 8, 9) {
		t.Fatalf("defaults = %+v %+v %+v", fg, bg, cursor)
	}
	if got := s.PaletteColor(1); got != vt.RGBColor(0xaa, 0xbb, 0xcc) {
		t.Fatalf("palette 1 = %+v", got)
	}
}

func TestLoadFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("font-size = 20\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.FontSize != 20 {
		t.Fatalf("font size = %d", cfg.FontSize)
	}

	if _, err := Load(filepath.Join(dir, "missing.toml")); err == nil {
		t.Fatal("expected an error for an explicit missing file")
	}
}

func TestDefaultPathNonEmpty(t *testing.T) {
	if DefaultPath() == "" || !strings.HasSuffix(DefaultPath(), filepath.Join("term", "config.toml")) {
		t.Fatalf("default path = %q", DefaultPath())
	}
}

func TestFontIndexNeedsFile(t *testing.T) { // An index without a file is meaningless.
	if _, err := Parse([]byte("font-index = 2\n")); err == nil {
		t.Fatal("font-index without font-file was accepted")
	}
	// A family alone does not satisfy the file requirement either.
	if _, err := Parse([]byte("font-family = \"Menlo\"\nfont-index = 2\n")); err == nil {
		t.Fatal("font-index with only font-family was accepted")
	}
	// family+file+index is valid: the file overrides the family.
	cfg, err := Parse([]byte("font-family = \"Menlo\"\nfont-file = \"/tmp/custom.ttf\"\nfont-index = 2\n"))
	if err != nil {
		t.Fatalf("family+file+index rejected: %v", err)
	}
	if cfg.FontFamily != "Menlo" || cfg.FontFile != "/tmp/custom.ttf" || cfg.FontIndex != 2 {
		t.Fatalf("font config = %+v", cfg)
	}
}

func TestStyleFontFamilies(t *testing.T) {
	cfg, err := Parse([]byte(`
font-family = "Fira Code"
font-family-bold = "Fira Code Bold"
font-family-italic = "Fira Code Italic"
font-family-bold-italic = "Fira Code Bold Italic"
`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.FontFamilyBold != "Fira Code Bold" ||
		cfg.FontFamilyItalic != "Fira Code Italic" ||
		cfg.FontFamilyBoldItalic != "Fira Code Bold Italic" {
		t.Fatalf("style families = %q/%q/%q",
			cfg.FontFamilyBold, cfg.FontFamilyItalic, cfg.FontFamilyBoldItalic)
	}
	if _, err := Parse([]byte("font-family-bold = \"Bad\\u0000Family\"\n")); err == nil {
		t.Fatal("a NUL in a style family was accepted")
	}
}

func TestInvalidThemeNames(t *testing.T) {
	for _, data := range []string{
		"[theme]\nname = \"../secret\"\n",
		"[theme]\nname = \"sub/dir\"\n",
		"[theme]\nname = `sub\\dir`\n",
		"[theme]\nname = \"..\"\n",
	} {
		if _, err := Parse([]byte(data)); err == nil {
			t.Errorf("accepted invalid theme name %q", data)
		}
	}
	// Surrounding whitespace is harmless and the canonical name wins.
	cfg, err := Parse([]byte("[theme]\nname = \"  apprentice  \"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Theme.Name != "apprentice" {
		t.Fatalf("theme.name = %q", cfg.Theme.Name)
	}
}

func TestThemeSelectionColor(t *testing.T) {
	cfg := Default()
	if got := cfg.Theme.SelectionColor(); got != vt.RGBColor(0x3b, 0x82, 0xf6) {
		t.Fatalf("default selection = %+v", got)
	}
	cfg, err := Parse([]byte("[theme]\nselection = \"#ff8800\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Theme.SelectionColor(); got != vt.RGBColor(0xff, 0x88, 0x00) {
		t.Fatalf("selection = %+v", got)
	}
	if _, err := Parse([]byte("[theme]\nselection = \"not-a-color\"\n")); err == nil {
		t.Fatal("invalid selection color was accepted")
	}
}

func TestReloadWatch(t *testing.T) {
	if !Default().Reload.Watch {
		t.Fatal("reload watching should default on")
	}
	cfg, err := Parse([]byte("[reload]\nwatch = false\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Reload.Watch {
		t.Fatal("[reload] watch = false was ignored")
	}
	if dump := Dump(cfg); !strings.Contains(dump, "[reload]") || !strings.Contains(dump, "watch = false") {
		t.Fatalf("dump does not expose reload watch:\n%s", dump)
	}
}

func TestParseTabBar(t *testing.T) {
	cfg, err := Parse([]byte(`
[tabbar]
font-family = "Menlo"
font-size = 12
font-index = 0

[tabbar.colors]
foreground = "#fafafa"
background = "#202020"
active-background = "#303030"
accent = "#ff8800"
`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TabBar.FontFamily != "Menlo" || cfg.TabBar.FontSize != 12 {
		t.Fatalf("tabbar = %+v", cfg.TabBar)
	}
	if cfg.TabBar.Colors.Foreground != "#fafafa" ||
		cfg.TabBar.Colors.Background != "#202020" ||
		cfg.TabBar.Colors.ActiveBackground != "#303030" ||
		cfg.TabBar.Colors.Accent != "#ff8800" {
		t.Fatalf("tabbar colors = %+v", cfg.TabBar.Colors)
	}
}

func TestParseBroadcast(t *testing.T) {
	cfg, err := Parse([]byte("[broadcast]\ncolor = \"#00ff00\"\nwidth = 4\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Broadcast.Color != "#00ff00" || cfg.Broadcast.Width != 4 {
		t.Fatalf("broadcast = %+v", cfg.Broadcast)
	}
}

func TestBroadcastValidation(t *testing.T) {
	cfg := Default()
	cfg.Broadcast.Width = 0
	if err := cfg.Validate(); err != nil {
		t.Fatalf("zero broadcast width: %v", err)
	}
	cfg = Default()
	cfg.Broadcast.Color = ""
	if err := cfg.Validate(); err != nil {
		t.Fatalf("empty broadcast color should use the red fallback: %v", err)
	}
	for _, bad := range []string{
		"[broadcast]\ncolor = \"not-a-color\"\n",
		"[broadcast]\nwidth = -1\n",
		"[broadcast]\nwidth = 33\n",
	} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("accepted invalid broadcast config %q", bad)
		}
	}
}

func TestTabBarValidation(t *testing.T) {
	cfg := Default()
	cfg.TabBar.FontSize = 12
	cfg.TabBar.FontFamily = "Menlo"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid tab bar: %v", err)
	}

	for _, bad := range []int{-1, 5, 201} {
		cfg := Default()
		cfg.TabBar.FontSize = bad
		if err := cfg.Validate(); err == nil {
			t.Fatalf("tabbar.font-size = %d was accepted", bad)
		}
	}
	for _, bad := range []string{"fixed", ""} {
		cfg := Default()
		cfg.TabBar.Width = bad
		if err := cfg.Validate(); err == nil {
			t.Fatalf("tabbar.width = %q was accepted", bad)
		}
	}
	for _, bad := range []int{-1, 5000} {
		cfg := Default()
		cfg.TabBar.MaxWidth = bad
		if err := cfg.Validate(); err == nil {
			t.Fatalf("tabbar.max-width = %d was accepted", bad)
		}
	}
	for _, bad := range []int{-1, 33} {
		cfg := Default()
		cfg.TabBar.DelimiterSize = bad
		if err := cfg.Validate(); err == nil {
			t.Fatalf("tabbar.delimiter-size = %d was accepted", bad)
		}
	}
	cfg = Default()
	cfg.TabBar.FontIndex = 1
	if err := cfg.Validate(); err == nil {
		t.Fatal("tabbar.font-index without font-file was accepted")
	}
	cfg = Default()
	cfg.TabBar.Colors.Accent = "not-a-color"
	if err := cfg.Validate(); err == nil {
		t.Fatal("invalid tabbar.colors.accent was accepted")
	}
	cfg = Default()
	cfg.TabBar.Colors.Delimiter = "not-a-color"
	if err := cfg.Validate(); err == nil {
		t.Fatal("invalid tabbar.colors.delimiter was accepted")
	}
	// Empty tab bar colors mean "follow the theme"; they must not be parsed.
	cfg = Default()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("empty tab bar colors: %v", err)
	}
	// Theme colors remain mandatory.
	cfg = Default()
	cfg.Theme.Background = ""
	if err := cfg.Validate(); err == nil {
		t.Fatal("an empty theme background was accepted")
	}
}

func TestParseFontLigatures(t *testing.T) {
	cfg, err := Parse([]byte("font-ligatures = true\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.FontLigatures {
		t.Fatal("font-ligatures was not enabled")
	}
	cfg, err = Parse([]byte("font-ligatures = false\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.FontLigatures {
		t.Fatal("font-ligatures was not disabled")
	}
}

func TestParseFontOSC50(t *testing.T) {
	cfg, err := Parse([]byte("font-osc50 = true\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.FontOSC50 {
		t.Fatal("font-osc50 was not enabled")
	}
	if !Default().FontOSC50 {
		t.Fatal("font-osc50 should default to true")
	}
	cfg, err = Parse([]byte("font-osc50 = false\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.FontOSC50 {
		t.Fatal("font-osc50 = false was ignored")
	}
}

func TestConfigDirFollowsXDG(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	if got, want := configDir(), filepath.Join(home, ".config", "term"); got != want {
		t.Fatalf("configDir = %q, want %q", got, want)
	}
	if got, want := DefaultPath(), filepath.Join(home, ".config", "term", "config.toml"); got != want {
		t.Fatalf("DefaultPath = %q, want %q", got, want)
	}

	xdg := filepath.Join(home, "xdg")
	t.Setenv("XDG_CONFIG_HOME", xdg)
	if got, want := configDir(), filepath.Join(xdg, "term"); got != want {
		t.Fatalf("XDG configDir = %q, want %q", got, want)
	}

	// XDG_CONFIG_HOME must be absolute; a relative value is ignored.
	t.Setenv("XDG_CONFIG_HOME", "relative/path")
	if got, want := configDir(), filepath.Join(home, ".config", "term"); got != want {
		t.Fatalf("relative-XDG configDir = %q, want %q", got, want)
	}
}

func TestLoadUsesLegacyDefaultWhenNewMissing(t *testing.T) {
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
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.FontSize != 15 {
		t.Fatalf("legacy config font-size = %d, want 15", cfg.FontSize)
	}

	// The XDG path wins once it exists.
	newPath := DefaultPath()
	if err := os.MkdirAll(filepath.Dir(newPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newPath, []byte("font-size = 17\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.FontSize != 17 {
		t.Fatalf("XDG config font-size = %d, want 17", cfg.FontSize)
	}
}

// TestValidateCursorLayoutColors pins the per-layout cursor color checks.
func TestValidateCursorLayoutColors(t *testing.T) {
	bad := Default()
	bad.Cursor.LayoutColors = map[string]string{"com.apple.keylayout.US": "not-a-color"}
	if err := bad.Validate(); err == nil {
		t.Fatal("invalid layout color accepted")
	}
	empty := Default()
	empty.Cursor.LayoutColors = map[string]string{"  ": "#00ff00"}
	if err := empty.Validate(); err == nil {
		t.Fatal("empty input-source id accepted")
	}
	ok := Default()
	ok.Cursor.LayoutColors = map[string]string{"com.apple.keylayout.US": "#00ff00"}
	if err := ok.Validate(); err != nil {
		t.Fatalf("valid layout colors rejected: %v", err)
	}
}
