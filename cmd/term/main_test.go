package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kiltum/term/internal/config"
	"github.com/kiltum/term/internal/fonts"
	"github.com/kiltum/term/vt"
)

func TestShellCommand(t *testing.T) {
	t.Setenv("SHELL", "/bin/zsh")

	prog, args := shellCommand("echo hi", nil, config.Shell{})
	if prog != "/bin/sh" || !reflect.DeepEqual(args, []string{"-c", "echo hi"}) {
		t.Fatalf("-e = %q %v", prog, args)
	}

	// Remaining argv after -e runs directly with its arguments.
	prog, args = shellCommand("vim", []string{"file.txt", "-R"}, config.Shell{})
	if prog != "vim" || !reflect.DeepEqual(args, []string{"file.txt", "-R"}) {
		t.Fatalf("-e argv = %q %v", prog, args)
	}

	prog, args = shellCommand("", nil, config.Shell{})
	if prog != "/bin/zsh" || !reflect.DeepEqual(args, []string{"-l"}) {
		t.Fatalf("default shell = %q %v", prog, args)
	}

	prog, args = shellCommand("", nil, config.Shell{Program: "/bin/fish", Args: []string{"-C", "echo"}})
	if prog != "/bin/fish" || !reflect.DeepEqual(args, []string{"-C", "echo"}) {
		t.Fatalf("configured shell = %q %v", prog, args)
	}

	prog, args = shellCommand("", nil, config.Shell{Args: []string{"-i"}})
	if prog != "/bin/zsh" || !reflect.DeepEqual(args, []string{"-i"}) {
		t.Fatalf("default shell with args = %q %v", prog, args)
	}
}

// TestShellCommandArgsDoNotAlias ensures the caller's flag.Args() slice is
// copied, since the returned argv is owned by the session configuration.
func TestShellCommandArgsDoNotAlias(t *testing.T) {
	rest := []string{"file.txt"}
	_, args := shellCommand("vim", rest, config.Shell{})
	args[0] = "mutated"
	if rest[0] != "file.txt" {
		t.Fatalf("returned argv aliases the caller's slice: %v", rest)
	}
}

func TestApplyCLIFontSizeValidates(t *testing.T) {
	cfg := config.Default()
	if err := applyCLIFontSize(&cfg, 100000); err == nil {
		t.Fatal("an out-of-range -font-size was accepted")
	}
	cfg = config.Default()
	if err := applyCLIFontSize(&cfg, 0); err != nil {
		t.Fatalf("no override failed validation: %v", err)
	}
	if cfg.FontSize != config.DefaultFontSize {
		t.Fatalf("font size = %d after a zero override", cfg.FontSize)
	}
	if err := applyCLIFontSize(&cfg, 18); err != nil || cfg.FontSize != 18 {
		t.Fatalf("override = %d, err = %v", cfg.FontSize, err)
	}
}

func TestMergedEnv(t *testing.T) {
	t.Setenv("TERM_TEST_BASE", "base")
	env := mergedEnv(map[string]string{"TERM_TEST_BASE": "override", "TERM_TEST_EXTRA": "x"})
	got := map[string]string{}
	for _, entry := range env {
		for i := 0; i < len(entry); i++ {
			if entry[i] == '=' {
				got[entry[:i]] = entry[i+1:]
				break
			}
		}
	}
	if got["TERM_TEST_BASE"] != "override" || got["TERM_TEST_EXTRA"] != "x" {
		t.Fatalf("merged env = %v", got)
	}
}

func TestCursorStyle(t *testing.T) {
	cases := map[string]vt.CursorStyle{
		"block":     vt.CursorBlock,
		"bar":       vt.CursorBar,
		"underline": vt.CursorUnderline,
		"":          vt.CursorBlock,
	}
	for name, want := range cases {
		if got := cursorStyle(name); got != want {
			t.Errorf("cursorStyle(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestConfigDir(t *testing.T) {
	if got := configDir("/tmp/x/config.toml"); got != "/tmp/x" {
		t.Fatalf("configDir = %q", got)
	}
	if got := configDir(""); got == "" {
		t.Fatal("default configDir is empty")
	}
}

func TestResolveFontDefaultsToEmbedded(t *testing.T) {
	face, err := resolveFont(config.Default(), "")
	if err != nil {
		t.Fatalf("resolveFont(default): %v", err)
	}
	if face.Data != nil || face.Index != 0 {
		t.Fatalf("default face = %+v, want the embedded font", face)
	}
}

// TestBuildReloadOptionsMatchesStartup keeps the reload path resolving the same
// fonts, bindings and colors as a fresh window.
func TestBuildOptionsRejectsBadKeybinding(t *testing.T) {
	cfg := config.Default()
	cfg.Keybindings = map[string]any{"cmd+x": "explode"}
	if _, err := buildUIOptions(cfg, ""); err == nil {
		t.Fatal("buildUIOptions accepted an invalid action")
	}
}

func TestChooseWorkingDir(t *testing.T) {
	cases := []struct {
		name       string
		configured string
		cwd        string
		home       string
		bundled    bool
		want       string
	}{
		{"configured wins", "/work", "/tmp", "/Users/u", true, "/work"},
		{"bundle starts home", "", "/", "/Users/u", true, "/Users/u"},
		{"root starts home", "", "/", "/Users/u", false, "/Users/u"},
		{"cli keeps cwd", "", "/tmp", "/Users/u", false, "/tmp"},
		{"empty cwd starts home", "", "", "/Users/u", false, "/Users/u"},
	}
	for _, tc := range cases {
		if got := chooseWorkingDir(tc.configured, tc.cwd, tc.home, tc.bundled); got != tc.want {
			t.Errorf("%s: chooseWorkingDir = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestParseUserShell(t *testing.T) {
	cases := map[string]string{
		"UserShell: /opt/homebrew/bin/bash\n": "/opt/homebrew/bin/bash",
		"UserShell: /bin/zsh":                 "/bin/zsh",
		"not a shell record":                  "",
		"":                                    "",
	}
	for in, want := range cases {
		if got := parseUserShell(in); got != want {
			t.Errorf("parseUserShell(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLocaleFromApple(t *testing.T) {
	cases := map[string]string{
		"en_US@rg=ruzzzz": "en_US.UTF-8",
		"ru-RU":           "ru_RU.UTF-8",
		"en_US":           "en_US.UTF-8",
		"":                "en_US.UTF-8",
		"C":               "en_US.UTF-8",
	}
	for in, want := range cases {
		if got := localeFromApple(in); got != want {
			t.Errorf("localeFromApple(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMergedEnvDropsEmptyLocale(t *testing.T) {
	t.Setenv("LC_CTYPE", "")
	t.Setenv("LC_COLLATE", "")
	t.Setenv("LC_ALL", "")
	t.Setenv("LANG", "")
	got := map[string]string{}
	for _, entry := range mergedEnv(map[string]string{"LC_NUMERIC": ""}) {
		for i := 0; i < len(entry); i++ {
			if entry[i] == '=' {
				got[entry[:i]] = entry[i+1:]
				break
			}
		}
	}
	if got["LANG"] == "" {
		t.Fatalf("merged env has no LANG: %v", got)
	}
	if !strings.HasSuffix(got["LANG"], ".UTF-8") {
		t.Fatalf("LANG = %q, want a UTF-8 locale", got["LANG"])
	}
	for _, key := range []string{"LC_CTYPE", "LC_COLLATE", "LC_ALL", "LC_NUMERIC"} {
		if v, ok := got[key]; ok && v == "" {
			t.Fatalf("%s survived as an empty value", key)
		}
	}
}

func TestStartupWorkingDirInheritance(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	inherited := t.TempDir()
	if got := startupWorkingDir("", inherited); got != inherited {
		t.Fatalf("inherited dir = %q, want %q", got, inherited)
	}
	if got := startupWorkingDir("/configured", inherited); got != "/configured" {
		t.Fatalf("configured dir = %q, want /configured", got)
	}
	if got := startupWorkingDir("", filepath.Join(inherited, "missing")); got != home && got != "/" {
		// In a bundle-style process with no HOME the home fallback is used;
		// otherwise the launch cwd is used. Either way a missing inherited
		// directory must not be returned.
		cwd, _ := os.Getwd()
		if got != cwd {
			t.Fatalf("missing inherited dir = %q, want %q or %q", got, home, cwd)
		}
	}
}

func TestResolveStyleFonts(t *testing.T) {
	if _, err := os.Stat("/System/Library/Fonts/Menlo.ttc"); err != nil {
		t.Skip("Menlo is not installed")
	}
	cfg := config.Default()
	cfg.FontFamily = "Menlo"
	res, err := resolveUISettings(cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	for name, face := range map[string]fonts.Face{
		"bold":        res.fontBold,
		"italic":      res.fontItalic,
		"bold-italic": res.fontBoldItalic,
	} {
		if len(face.Data) == 0 {
			t.Fatalf("%s face was not inferred from Menlo", name)
		}
	}

	cfg.FontFamilyBold = "Definitely Not Installed"
	if _, err := resolveUISettings(cfg, ""); err == nil {
		t.Fatal("an unknown explicit style family was accepted")
	}
}
