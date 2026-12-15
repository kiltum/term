package config

import (
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestDumpRoundTripDefault(t *testing.T) {
	dump := Dump(Default())
	if !strings.Contains(dump, "font-family") || !strings.Contains(dump, "[selection]") ||
		!strings.Contains(dump, "[tabbar]") || !strings.Contains(dump, "[tabbar.colors]") ||
		!strings.Contains(dump, "[broadcast]") {
		t.Fatalf("dump is missing sections:\n%s", dump)
	}
	cfg, err := Parse([]byte(dump))
	if err != nil {
		t.Fatalf("parse dumped config: %v\n%s", err, dump)
	}
	if !reflect.DeepEqual(cfg, Default()) {
		t.Fatalf("round trip differs:\ngot  %+v\nwant %+v", cfg, Default())
	}
}

func TestDumpRoundTripCustom(t *testing.T) {
	cfg := Default()
	cfg.FontFamily = "Menlo"
	cfg.FontFile = ""
	cfg.FontIndex = 0
	cfg.FontFamilyBold = "Menlo Bold"
	cfg.FontFamilyItalic = "Menlo Italic"
	cfg.FontFamilyBoldItalic = "Menlo Bold Italic"
	cfg.FontSize = 18
	cfg.FontFallback = false
	cfg.FontLigatures = true
	cfg.FontOSC50 = true
	cfg.FallbackFonts = []string{"Menlo", "Arial Unicode MS"}
	cfg.EmojiFont = "Noto Color Emoji"
	cfg.LineHeight = 1.25
	cfg.Scrollback = 5000
	cfg.ScrollMultiplier = 2.5
	cfg.Window = Window{Title: "dev", Width: 1200, Height: 800, Padding: 12, Opacity: 0.95, AttachInPlace: false}
	cfg.Background = Background{Fit: "contain", Opacity: 0.8}
	cfg.TabBar = TabBar{
		FontFamily:    "Menlo",
		FontSize:      12,
		Width:         "fill",
		MaxWidth:      240,
		DelimiterSize: 2,
		Colors: TabBarColors{
			Foreground:       "#fafafa",
			Background:       "#202020",
			ActiveBackground: "#303030",
			Accent:           "#ff8800",
			Delimiter:        "#555555",
		},
	}
	cfg.Shell = Shell{Program: "/bin/zsh", Args: []string{"-l"}, WorkingDirectory: "/tmp"}
	cfg.Env = map[string]string{"TERM": "xterm-256color", "EDITOR": "vi"}
	cfg.Theme.Name = DefaultThemeName
	cfg.Theme.Foreground = "#f0f0f0"
	cfg.Theme.Background = "#101010"
	cfg.Theme.Cursor = "#ff0000"
	cfg.Theme.Selection = "#00ff00"
	cfg.Theme.Palette[0] = "#010101"
	cfg.Cursor = Cursor{Style: "bar", Blink: true, LayoutColors: map[string]string{
		"com.apple.keylayout.US":         "#00ff00",
		"com.apple.keylayout.RussianWin": "#ff0000",
	}}
	cfg.Clipboard.OSC52 = "allow"
	cfg.Notifications.Enabled = false
	cfg.Bell.Sound = false
	cfg.Paste.Warn = false
	cfg.Paste.MaxBytes = 8 << 20
	cfg.Selection = Selection{CopyOnSelect: true, ClearOnCopy: true}
	cfg.Broadcast = Broadcast{Color: "#00ff00", Width: 4}
	cfg.Search = Search{Case: "sensitive"}

	dump := Dump(cfg)
	got, err := Parse([]byte(dump))
	if err != nil {
		t.Fatalf("parse dumped config: %v\n%s", err, dump)
	}
	if !reflect.DeepEqual(got, cfg) {
		t.Fatalf("round trip differs:\ngot  %+v\nwant %+v\n%s", got, cfg, dump)
	}
}

func TestParseNewOptions(t *testing.T) {
	cfg, err := Parse([]byte(`
font-family = "Menlo"
font-size = 16
line-height = 1.2
scroll-multiplier = 5

[window]
title = "x"
width = 1000
height = 700

[shell]
program = "/bin/zsh"
args = ["-l"]
working-directory = "/tmp"

[env]
TERM = "xterm-256color"
EDITOR = "vi"

[cursor]
style = "underline"
blink = true

[selection]
copy-on-select = true
clear-on-copy = true

[search]
case = "insensitive"
`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.FontFamily != "Menlo" || cfg.FontSize != 16 || cfg.LineHeight != 1.2 || cfg.ScrollMultiplier != 5 {
		t.Fatalf("font/scroll options = %+v", cfg)
	}
	if cfg.Window.Title != "x" || cfg.Window.Width != 1000 || cfg.Window.Height != 700 {
		t.Fatalf("window = %+v", cfg.Window)
	}
	if cfg.Shell.Program != "/bin/zsh" || len(cfg.Shell.Args) != 1 || cfg.Shell.WorkingDirectory != "/tmp" {
		t.Fatalf("shell = %+v", cfg.Shell)
	}
	if cfg.Env["TERM"] != "xterm-256color" || cfg.Env["EDITOR"] != "vi" {
		t.Fatalf("env = %+v", cfg.Env)
	}
	if cfg.Cursor.Style != "underline" || !cfg.Cursor.Blink {
		t.Fatalf("cursor = %+v", cfg.Cursor)
	}
	if !cfg.Selection.CopyOnSelect || !cfg.Selection.ClearOnCopy {
		t.Fatalf("selection = %+v", cfg.Selection)
	}
	if cfg.Search.Case != "insensitive" {
		t.Fatalf("search = %+v", cfg.Search)
	}
}

func TestValidateNewOptions(t *testing.T) {
	bad := []string{
		"line-height = 0.1",
		"scroll-multiplier = 0",
		"[window]\nwidth = 10",
		"[cursor]\nstyle = \"blink\"",
		"[search]\ncase = \"fuzzy\"",
		"[theme]\nfile = \"/tmp/x\"",
	}
	for _, data := range bad {
		if _, err := Parse([]byte(data)); err == nil {
			t.Errorf("accepted invalid config %q", data)
		}
	}
}

func TestNamedThemeAndOverrides(t *testing.T) {
	cfg, err := Parse([]byte("[theme]\nname = \"apprentice\"\nforeground = \"#ffffff\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Theme.Name != "apprentice" {
		t.Fatalf("theme name = %q", cfg.Theme.Name)
	}
	if cfg.Theme.Foreground != "#ffffff" {
		t.Fatalf("foreground override = %q", cfg.Theme.Foreground)
	}
	if cfg.Theme.Background != "#262626" || cfg.Theme.Selection != "#87afd7" {
		t.Fatalf("apprentice colors = %+v", cfg.Theme)
	}
	if cfg.Theme.Palette[1] != "#af5f5f" || cfg.Theme.Palette[9] != "#ff8700" {
		t.Fatalf("apprentice palette = %v", cfg.Theme.Palette)
	}
}

func TestEmbeddedThemeByName(t *testing.T) {
	cfg, err := Parse([]byte("[theme]\nname = \"rose pine moon\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Theme.Name != "Rose Pine Moon" || cfg.Theme.File != "" {
		t.Fatalf("selectors = %+v", cfg.Theme)
	}
	if cfg.Theme.Background != "#232136" || cfg.Theme.Palette[1] != "#eb6f92" {
		t.Fatalf("theme colors = %+v", cfg.Theme)
	}
	got, err := Parse([]byte(Dump(cfg)))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, cfg) {
		t.Fatalf("embedded theme round trip:\ngot  %+v\nwant %+v", got, cfg)
	}
}

func TestThemeFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "theme.toml")
	data := `[colors.primary]
foreground = "#b2cacd"
background = "#03191b"
[colors.selection]
background = "#083d44"
[colors.cursor]
cursor = "#b2cacd"
[colors.normal]
black = "#324a4d"
red = "#e66533"
green = "#49e9a6"
yellow = "#e4b781"
blue = "#49ace9"
magenta = "#df769b"
cyan = "#49d6e9"
white = "#b2cacd"
[colors.bright]
black = "#47686c"
red = "#e97749"
green = "#60ebb1"
yellow = "#e69533"
blue = "#60b6eb"
magenta = "#e798b3"
cyan = "#60dbeb"
white = "#c1d4d7"
`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Parse([]byte("[theme]\nfile = " + strconv.Quote(path) + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Theme.File != path || cfg.Theme.Name != "" {
		t.Fatalf("theme selectors = %+v", cfg.Theme)
	}
	if cfg.Theme.Background != "#03191b" || cfg.Theme.Palette[9] != "#e97749" {
		t.Fatalf("theme file colors = %+v", cfg.Theme)
	}
	// The dumped resolved config round-trips through the same file.
	got, err := Parse([]byte(Dump(cfg)))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, cfg) {
		t.Fatalf("theme file round trip:\ngot  %+v\nwant %+v", got, cfg)
	}
}

func TestThemeErrors(t *testing.T) {
	for _, data := range []string{
		"[theme]\nname = \"nope\"\n",
		"[theme]\nname = \"default\"\nfile = \"/tmp/x\"\n",
		"[theme]\nname = \"default\"\npalette = [\"#000000\"]\n",
	} {
		if _, err := Parse([]byte(data)); err == nil {
			t.Errorf("accepted %q", data)
		}
	}
}

func TestLoadResolvesThemeRelativeToConfig(t *testing.T) {
	dir := t.TempDir()
	theme := filepath.Join(dir, "theme.toml")
	if err := os.WriteFile(theme, []byte("[colors.primary]\nforeground = \"#112233\"\nbackground = \"#445566\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("[theme]\nfile = \"theme.toml\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Theme.Background != "#445566" || cfg.Theme.Foreground != "#112233" {
		t.Fatalf("theme = %+v", cfg.Theme)
	}
}

func TestThemeNameAutoDiscovery(t *testing.T) {
	dir := t.TempDir()
	themesDir := filepath.Join(dir, "themes")
	if err := os.MkdirAll(themesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(themesDir, "mine.toml"),
		[]byte("[colors.primary]\nforeground = \"#abcdef\"\nbackground = \"#123456\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("[theme]\nname = \"mine\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Theme.Name != "" || cfg.Theme.File != filepath.Join(themesDir, "mine.toml") {
		t.Fatalf("selectors = %+v", cfg.Theme)
	}
	if cfg.Theme.Foreground != "#abcdef" || cfg.Theme.Background != "#123456" {
		t.Fatalf("theme = %+v", cfg.Theme)
	}
}

func TestKeybindingsMerge(t *testing.T) {
	// An action-first assignment replaces every default key for that action.
	cfg, err := Parse([]byte("[keybindings]\ncopy = \"super+c\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if action := cfg.Keybindings["super+c"]; action != "copy" {
		t.Fatalf("super+c = %q", action)
	}
	if _, ok := cfg.Keybindings["cmd+c"]; ok {
		t.Fatalf("old copy key left bound: %v", cfg.Keybindings)
	}
	if cfg.Keybindings["cmd+v"] != "paste" {
		t.Fatalf("other defaults changed: %v", cfg.Keybindings)
	}

	// "none" removes an action.
	cfg, err = Parse([]byte("[keybindings]\ncopy = \"none\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg.Keybindings["cmd+c"]; ok {
		t.Fatalf("cmd+c still bound: %v", cfg.Keybindings)
	}
	if cfg.Keybindings["cmd+v"] != "paste" {
		t.Fatalf("other defaults changed: %v", cfg.Keybindings)
	}

	// Action names normalize, and arrays bind several keys to one action.
	cfg, err = Parse([]byte("[keybindings]\nClear_Search = \"ctrl+shift+k\"\nfont-increase = [\"cmd+equal\", \"cmd+shift+plus\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Keybindings["ctrl+shift+k"]; got != "clear-search" {
		t.Fatalf("ctrl+shift+k = %q", got)
	}
	if cfg.Keybindings["cmd+equal"] != "font-increase" || cfg.Keybindings["cmd+shift+plus"] != "font-increase" {
		t.Fatalf("font-increase keys = %v", cfg.Keybindings)
	}
	if _, ok := cfg.Keybindings["cmd+plus"]; ok {
		t.Fatalf("replaced font default left bound: %v", cfg.Keybindings)
	}
}

func TestKeybindingsDumpRoundTrip(t *testing.T) {
	cfg, err := Parse([]byte(`
[keybindings]
copy = "none"
paste = "super+v"
new-window = "super+n"
clear-search = "ctrl+shift+k"
font-increase = ["cmd+equal", "cmd+shift+plus"]
`))
	if err != nil {
		t.Fatal(err)
	}
	dump := Dump(cfg)
	if !strings.Contains(dump, "[keybindings]") {
		t.Fatalf("dump lacks keybindings:\n%s", dump)
	}
	if !strings.Contains(dump, "copy = \"none\"") {
		t.Fatalf("dump lacks unbinding:\n%s", dump)
	}
	if !strings.Contains(dump, `clear-search = "ctrl+shift+k"`) ||
		!strings.Contains(dump, `font-increase = ["cmd+equal", "cmd+shift+plus"]`) {
		t.Fatalf("dump lacks action-first bindings:\n%s", dump)
	}
	got, err := Parse([]byte(dump))
	if err != nil {
		t.Fatalf("parse dumped config: %v\n%s", err, dump)
	}
	if !reflect.DeepEqual(got.Keybindings, cfg.Keybindings) {
		t.Fatalf("keybindings round trip:\ngot  %v\nwant %v", got.Keybindings, cfg.Keybindings)
	}
}

func TestKeybindingsErrors(t *testing.T) {
	for _, data := range []string{
		"[keybindings]\ncopy = \"cmd+notakey\"\n",
		"[keybindings]\nexplode = \"cmd+x\"\n",
		"[keybindings]\ncopy = \"cmd+x\"\npaste = \"cmd+x\"\n",
		"[keybindings]\ncopy = 3\n",
		"[keybindings]\nnone = \"cmd+x\"\n",
		"[keybindings]\ncopy = []\n",
		"[keybindings]\n\"cmd+c\" = \"copy\"\n",
	} {
		if _, err := Parse([]byte(data)); err == nil {
			t.Errorf("accepted %q", data)
		}
	}
}

func TestDumpCommentsUnchangedDefaults(t *testing.T) {
	dump := Dump(Default())
	for _, want := range []string{
		"# font-family = \"\"",
		"# font-size = 14",
		"# scrollback = 10000",
		"# title = \"term\"",
		"# width = 900",
		"# style = \"block\"",
		"# osc52 = \"ask\"",
		"# case = \"insensitive\"",
		"# color = \"#ff0000\"",
		"# width = 2",
		"# copy = \"cmd+c\"",
		"# font-increase = [\"cmd+equal\", \"cmd+plus\", \"cmd+shift+equal\", \"cmd+shift+plus\"]",
	} {
		if !strings.Contains(dump, want) {
			t.Errorf("default dump lacks commented %q:\n%s", want, dump)
		}
	}
	for _, bad := range []string{
		"\nfont-size = 14\n",
		"\ncopy = \"cmd+c\"\n",
		"\ntitle = \"term\"\n",
	} {
		if strings.Contains(dump, bad) {
			t.Errorf("default dump has an active default %q:\n%s", bad, dump)
		}
	}
	if _, err := Parse([]byte(dump)); err != nil {
		t.Fatalf("parse default dump: %v", err)
	}
}

func TestDumpKeepsChangesActiveAndCommentsDerivedThemeColors(t *testing.T) {
	cfg, err := Parse([]byte(`
font-size = 18
[window]
title = "dev"
[theme]
name = "rose pine moon"
[selection]
copy-on-select = true
[keybindings]
copy = "super+c"
`))
	if err != nil {
		t.Fatal(err)
	}
	dump := Dump(cfg)
	for _, want := range []string{
		"font-size = 18",
		"title = \"dev\"",
		"name = \"Rose Pine Moon\"",
		"copy-on-select = true",
		"copy = \"super+c\"",
	} {
		if !strings.Contains(dump, want) {
			t.Errorf("dump lacks active %q:\n%s", want, dump)
		}
	}
	for _, want := range []string{
		"# foreground = \"#e0def4\"",
		"# background = \"#232136\"",
		"# palette = [",
		"# width = 900",
		"# paste = \"cmd+v\"",
	} {
		if !strings.Contains(dump, want) {
			t.Errorf("dump lacks commented derived/default %q:\n%s", want, dump)
		}
	}
	got, err := Parse([]byte(dump))
	if err != nil {
		t.Fatalf("parse expanded dump: %v", err)
	}
	if !reflect.DeepEqual(got, cfg) {
		t.Fatalf("expanded dump changed behavior:\ngot  %+v\nwant %+v", got, cfg)
	}
}

func TestDumpQuotesEnvKeys(t *testing.T) {
	cfg := Default()
	cfg.Env = map[string]string{
		"A.B":     "1",
		"plain":   "two",
		"weird\"": "three",
	}
	dump := Dump(cfg)
	if !strings.Contains(dump, `"A.B" = "1"`) {
		t.Fatalf("dump does not quote an env key containing a dot:\n%s", dump)
	}
	got, err := Parse([]byte(dump))
	if err != nil {
		t.Fatalf("parse dumped config: %v\n%s", err, dump)
	}
	if !reflect.DeepEqual(got.Env, cfg.Env) {
		t.Fatalf("env round trip:\ngot  %v\nwant %v\n%s", got.Env, cfg.Env, dump)
	}
}

func TestDumpEscapesControlCharacters(t *testing.T) {
	cfg := Default()
	cfg.Window.Title = "a\x01b\nc\rd\te"
	cfg.Shell.Program = "sh\x02"
	cfg.Shell.Args = []string{"-\x03"}
	cfg.Shell.WorkingDirectory = "/tmp/\x04"
	cfg.Env = map[string]string{"K": "v\x05\x7f"}

	dump := Dump(cfg)
	for i := 0; i < len(dump); i++ {
		if dump[i] < 0x20 && dump[i] != '\n' {
			t.Fatalf("dump contains a raw control byte 0x%02x at %d:\n%s", dump[i], i, dump)
		}
	}
	if strings.Contains(dump, "\\x") || strings.Contains(dump, "\\a") {
		t.Fatalf("dump uses a non-TOML Go escape:\n%s", dump)
	}
	for _, want := range []string{`\u0001`, `\u0002`, `\u0003`, `\u0004`, `\u0005`, `\u007F`, `\n`, `\r`, `\t`} {
		if !strings.Contains(dump, want) {
			t.Errorf("dump lacks escape %q:\n%s", want, dump)
		}
	}

	got, err := Parse([]byte(dump))
	if err != nil {
		t.Fatalf("parse dumped config: %v\n%s", err, dump)
	}
	if got.Window.Title != cfg.Window.Title {
		t.Errorf("title = %q, want %q", got.Window.Title, cfg.Window.Title)
	}
	if got.Shell.Program != cfg.Shell.Program || got.Shell.WorkingDirectory != cfg.Shell.WorkingDirectory {
		t.Errorf("shell = %+v", got.Shell)
	}
	if !reflect.DeepEqual(got.Shell.Args, cfg.Shell.Args) {
		t.Errorf("args = %q, want %q", got.Shell.Args, cfg.Shell.Args)
	}
	if got.Env["K"] != cfg.Env["K"] {
		t.Errorf("env K = %q, want %q", got.Env["K"], cfg.Env["K"])
	}
}

func TestDumpNonFiniteFloats(t *testing.T) {
	cases := []struct {
		name string
		v    float64
		want string
	}{
		{"nan", math.NaN(), "nan"},
		{"+inf", math.Inf(1), "inf"},
		{"-inf", math.Inf(-1), "-inf"},
	}
	for _, tc := range cases {
		if got := float(tc.v); got != tc.want {
			t.Errorf("float(%v) = %q, want %q", tc.v, got, tc.want)
		}
	}

	cfg := Default()
	cfg.LineHeight = math.NaN()
	cfg.ScrollMultiplier = math.Inf(1)
	dump := Dump(cfg)
	if strings.Contains(dump, "NaN") || strings.Contains(dump, "+Inf") || strings.Contains(dump, "-Inf") {
		t.Fatalf("dump emitted a Go-only float spelling:\n%s", dump)
	}
	if !strings.Contains(dump, "line-height = nan") || !strings.Contains(dump, "scroll-multiplier = inf") {
		t.Fatalf("dump lacks TOML non-finite floats:\n%s", dump)
	}
	if _, err := Parse([]byte(dump)); err == nil {
		t.Fatal("validation accepted non-finite line-height/scroll-multiplier")
	}

	for _, mutate := range []func(*Config){
		func(c *Config) { c.LineHeight = math.NaN() },
		func(c *Config) { c.LineHeight = math.Inf(1) },
		func(c *Config) { c.ScrollMultiplier = math.NaN() },
		func(c *Config) { c.ScrollMultiplier = math.Inf(-1) },
	} {
		bad := Default()
		mutate(&bad)
		if err := bad.Validate(); err == nil {
			t.Errorf("Validate accepted non-finite value: %+v", bad)
		}
	}
}

func TestDumpFamilyFileIndexRoundTrip(t *testing.T) {
	cfg := Default()
	cfg.FontFamily = "Menlo"
	cfg.FontFile = "/tmp/custom.ttc"
	cfg.FontIndex = 3
	dump := Dump(cfg)
	got, err := Parse([]byte(dump))
	if err != nil {
		t.Fatalf("parse dumped config: %v\n%s", err, dump)
	}
	if got.FontFamily != cfg.FontFamily || got.FontFile != cfg.FontFile || got.FontIndex != cfg.FontIndex {
		t.Fatalf("font round trip: got %+v, want %+v", got, cfg)
	}
}

func TestKeybindingsSwapAndUnbindThenClaim(t *testing.T) {
	// Swapping two default actions must not depend on action order.
	cfg, err := Parse([]byte("[keybindings]\ncopy = \"cmd+v\"\npaste = \"cmd+c\"\n"))
	if err != nil {
		t.Fatalf("swap rejected: %v", err)
	}
	if cfg.Keybindings["cmd+v"] != "copy" || cfg.Keybindings["cmd+c"] != "paste" {
		t.Fatalf("swap result = %v", cfg.Keybindings)
	}

	// Unbinding an action releases its old key for another action to claim.
	cfg, err = Parse([]byte("[keybindings]\ncopy = \"none\"\npaste = \"cmd+c\"\n"))
	if err != nil {
		t.Fatalf("unbind-then-claim rejected: %v", err)
	}
	if cfg.Keybindings["cmd+c"] != "paste" {
		t.Fatalf("cmd+c = %q, want paste", cfg.Keybindings["cmd+c"])
	}
	if _, ok := cfg.Keybindings["cmd+v"]; ok {
		t.Fatalf("cmd+v should have been released with paste's old binding: %v", cfg.Keybindings)
	}
	for spec, action := range cfg.Keybindings {
		if action == "copy" {
			t.Fatalf("copy still bound at %q", spec)
		}
	}
}

func TestKeybindingsDuplicateCanonicalActions(t *testing.T) {
	for _, data := range []string{
		"[keybindings]\ncopy = \"cmd+x\"\nCopy = \"cmd+y\"\n",
		"[keybindings]\nsearch_next = \"cmd+j\"\nsearch-next = \"cmd+k\"\n",
		"[keybindings]\nFont_Increase = \"cmd+x\"\nfont-increase = \"cmd+y\"\n",
	} {
		if _, err := Parse([]byte(data)); err == nil {
			t.Errorf("accepted duplicate canonical action names:\n%s", data)
		}
	}
}

func TestDumpCommentsExplicitDefaults(t *testing.T) {
	cfg, err := Parse([]byte(`
font-size = 14
scrollback = 10000

[window]
title = "term"
width = 900
height = 600

[selection]
copy-on-select = false
clear-on-copy = false
`))
	if err != nil {
		t.Fatal(err)
	}
	dump := Dump(cfg)
	for _, want := range []string{
		"# font-size = 14",
		"# scrollback = 10000",
		"# title = \"term\"",
		"# width = 900",
		"# height = 600",
		"# copy-on-select = false",
		"# clear-on-copy = false",
	} {
		if !strings.Contains(dump, want) {
			t.Errorf("dump lacks commented explicit default %q:\n%s", want, dump)
		}
	}
	got, err := Parse([]byte(dump))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, cfg) {
		t.Fatalf("explicit defaults round trip:\ngot  %+v\nwant %+v", got, cfg)
	}
}

// TestDumpForPath pins the header: the file path on the first line and a safe
// write-back hint that does not redirect onto the file term reads.
func TestDumpForPath(t *testing.T) {
	cfg := Default()
	cfg.FontSize = 17
	path := "/home/u/.config/term/config.toml"
	out := DumpFor(cfg, path)
	lines := strings.Split(out, "\n")
	if !strings.Contains(lines[0], path) {
		t.Fatalf("first line = %q, want the config path", lines[0])
	}
	if !strings.Contains(out, "mkdir -p '/home/u/.config/term' && term -dump-config > '"+path+".new' && mv '"+path+".new' '"+path+"'") {
		t.Fatalf("write-back hint missing or unsafe:\n%s", out)
	}
	if strings.Contains(out, "term -config") {
		t.Fatalf("default-path hint must not require a config file:\n%s", out)
	}
	got, err := Parse([]byte(out))
	if err != nil {
		t.Fatalf("dump does not parse: %v", err)
	}
	if !reflect.DeepEqual(got, cfg) {
		t.Fatalf("dump round trip differs:\ngot  %+v\nwant %+v", got, cfg)
	}
	// Without a path the header stays generic and no hint appears.
	plain := Dump(cfg)
	if strings.Contains(plain, "Write these settings back") {
		t.Fatal("path-free dump carries the write-back hint")
	}
	if !strings.HasPrefix(plain, "# term configuration\n") {
		t.Fatalf("path-free first line = %q", strings.SplitN(plain, "\n", 2)[0])
	}
}

// TestDumpForExplicit pins that a -config path is repeated in the hint.
func TestDumpForExplicit(t *testing.T) {
	path := "/home/u/my config.toml"
	out := DumpForExplicit(Default(), path)
	if !strings.Contains(out, "term -config '"+path+"' -dump-config > '"+path+".new'") {
		t.Fatalf("explicit hint missing the flag:\n%s", out)
	}
}

// TestDumpPathCannotInjectConfig pins that control characters in the path
// stay inside the header comment and the command stays shell-safe.
func TestDumpPathCannotInjectConfig(t *testing.T) {
	path := "/tmp/evil\nfont-size = 99/config.toml"
	out := DumpForExplicit(Default(), path)
	if strings.Contains(out, "\nfont-size = 99") {
		t.Fatalf("path injected an active setting:\n%s", out)
	}
	if _, err := Parse([]byte(out)); err != nil {
		t.Fatalf("dump with a control character does not parse: %v", err)
	}
	if !strings.Contains(out, `/tmp/evil?font-size = 99/config.toml`) {
		t.Fatalf("header path not sanitized:\n%s", strings.SplitN(out, "\n", 2)[0])
	}
	if strings.Contains(out, "term -config") {
		t.Fatalf("write-back hint printed for an unsplittable path:\n%s", out)
	}

	// $ and backticks must not be expanded by the shell that runs the hint.
	dollar := "/tmp/a$HOME`id`/config.toml"
	out = DumpForExplicit(Default(), dollar)
	if !strings.Contains(out, "term -config '"+dollar+"'") {
		t.Fatalf("metacharacters not single-quoted:\n%s", out)
	}
}

// TestResolvePath pins which file -dump-config reports: the explicit path
// wins, otherwise the XDG default.
func TestResolvePath(t *testing.T) {
	if got := ResolvePath("/explicit/config.toml"); got != "/explicit/config.toml" {
		t.Fatalf("explicit path = %q", got)
	}
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	want := filepath.Join(root, "term", "config.toml")
	if got := ResolvePath(""); got != want {
		t.Fatalf("default path = %q, want %q", got, want)
	}
}
