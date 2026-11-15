package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestDumpRoundTripDefault(t *testing.T) {
	dump := Dump(Default())
	if !strings.Contains(dump, "font-family") || !strings.Contains(dump, "[selection]") {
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
	cfg.FontSize = 18
	cfg.LineHeight = 1.25
	cfg.Scrollback = 5000
	cfg.ScrollMultiplier = 2.5
	cfg.Window = Window{Title: "dev", Width: 1200, Height: 800}
	cfg.Shell = Shell{Program: "/bin/zsh", Args: []string{"-l"}, WorkingDirectory: "/tmp"}
	cfg.Env = map[string]string{"TERM": "xterm-256color", "EDITOR": "vi"}
	cfg.Theme.Name = DefaultThemeName
	cfg.Theme.Foreground = "#f0f0f0"
	cfg.Theme.Background = "#101010"
	cfg.Theme.Cursor = "#ff0000"
	cfg.Theme.Selection = "#00ff00"
	cfg.Theme.Palette[0] = "#010101"
	cfg.Cursor = Cursor{Style: "bar", Blink: true}
	cfg.Clipboard.OSC52 = "allow"
	cfg.Notifications.Enabled = false
	cfg.Bell.Sound = false
	cfg.Paste.Warn = false
	cfg.Selection = Selection{CopyOnSelect: true, ClearOnCopy: true}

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
}

func TestValidateNewOptions(t *testing.T) {
	bad := []string{
		"line-height = 0.1",
		"scroll-multiplier = 0",
		"[window]\nwidth = 10",
		"[cursor]\nstyle = \"blink\"",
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
