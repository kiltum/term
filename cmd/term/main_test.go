package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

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

func TestWindowGroupLifecycle(t *testing.T) {
	g := newWindowGroup()
	g.add()
	zero := make(chan struct{})
	go func() {
		g.waitZero()
		close(zero)
	}()
	g.done()
	select {
	case <-zero:
	case <-time.After(time.Second):
		t.Fatal("waitZero did not observe an empty group")
	}
	if !g.addIfIdle() {
		t.Fatal("addIfIdle refused an idle group")
	}
	if g.addIfIdle() {
		t.Fatal("addIfIdle added a second window")
	}
	g.quit()
	if !g.isQuitting() {
		t.Fatal("quit was not recorded")
	}
	if g.addIfIdle() {
		t.Fatal("addIfIdle added a window after quit")
	}
	if g.add() {
		t.Fatal("add started a window after quit")
	}
}

func TestWindowGroupWaitWorkWakesOnReopen(t *testing.T) {
	g := newWindowGroup()
	woke := make(chan struct{})
	go func() {
		g.waitWork()
		close(woke)
	}()
	select {
	case <-woke:
		t.Fatal("waitWork returned while idle")
	case <-time.After(10 * time.Millisecond):
	}
	if !g.addIfIdle() {
		t.Fatal("addIfIdle failed")
	}
	select {
	case <-woke:
	case <-time.After(time.Second):
		t.Fatal("waitWork did not wake on a reopened window")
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

func TestWindowFailure(t *testing.T) {
	if windowFailure(nil, true) || windowFailure(nil, false) {
		t.Fatal("a clean exit must not fail the process")
	}
	exitErr := exec.Command("/bin/sh", "-c", "exit 1").Run()
	var wantExit *exec.ExitError
	if !errors.As(exitErr, &wantExit) {
		t.Fatalf("setup: expected an *exec.ExitError, got %v", exitErr)
	}
	if !windowFailure(exitErr, true) {
		t.Fatal("-e exit status was ignored")
	}
	if windowFailure(exitErr, false) {
		t.Fatal("an interactive shell's exit status failed the process")
	}
	if !windowFailure(errors.New("startup"), false) {
		t.Fatal("a startup error was ignored")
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
func TestBuildReloadOptionsMatchesStartup(t *testing.T) {
	cfg := config.Default()
	cfg.FontSize = 17
	cfg.LineHeight = 1.3
	cfg.FontLigatures = true
	cfg.Scrollback = 4321
	cfg.Search.Case = "sensitive"
	cfg.Cursor.Style = "bar"

	opts, err := buildUIOptions(cfg, "")
	if err != nil {
		t.Fatalf("buildUIOptions: %v", err)
	}
	ro, err := buildReloadOptions(cfg, "")
	if err != nil {
		t.Fatalf("buildReloadOptions: %v", err)
	}

	if ro.Title != opts.Title || ro.FontSize != opts.FontSize ||
		ro.LineHeight != opts.LineHeight || ro.Ligatures != opts.Ligatures ||
		ro.Scrollback == nil || *ro.Scrollback != opts.Scrollback ||
		ro.SearchCase != opts.SearchCase {
		t.Fatalf("reload/startup mismatch:\nopts %+v\nreload %+v", opts, ro)
	}
	if string(ro.FontData) != string(opts.FontData) || ro.FontIndex != opts.FontIndex {
		t.Fatal("primary font differs between startup and reload")
	}
	if len(ro.FallbackFonts) != len(opts.FallbackFonts) {
		t.Fatalf("fallback fonts = %d, want %d", len(ro.FallbackFonts), len(opts.FallbackFonts))
	}
	if len(ro.Keybindings) != len(opts.Keybindings) {
		t.Fatalf("bindings = %d, want %d", len(ro.Keybindings), len(opts.Keybindings))
	}
	if ro.TabBar.FontSize != opts.TabBar.FontSize || ro.TabBar.Foreground != opts.TabBar.Foreground ||
		ro.TabBar.Background != opts.TabBar.Background {
		t.Fatalf("tab bar options differ: %+v vs %+v", ro.TabBar, opts.TabBar)
	}
	if ro.BackgroundColor != opts.BackgroundColor || ro.ForegroundColor != opts.ForegroundColor ||
		ro.SelectionColor != opts.SelectionColor {
		t.Fatal("theme colors differ between startup and reload")
	}
	if ro.AllowOSCFont != opts.AllowOSCFont || ro.ResolveFont == nil || opts.ResolveFont == nil {
		t.Fatal("OSC 50 settings differ between startup and reload")
	}
}

func TestBuildReloadOptionsApplyScreen(t *testing.T) {
	cfg := config.Default()
	cfg.Scrollback = 4321
	cfg.Cursor.Style = "bar"
	cfg.Cursor.Blink = true
	cfg.Theme.Background = "#010203"

	ro, err := buildReloadOptions(cfg, "")
	if err != nil {
		t.Fatalf("buildReloadOptions: %v", err)
	}
	if ro.ApplyScreen == nil {
		t.Fatal("reload options have no screen callback")
	}
	sc := vt.New(80, 24)
	if err := ro.ApplyScreen(sc); err != nil {
		t.Fatalf("ApplyScreen: %v", err)
	}
	cur := sc.Cursor()
	if cur.Style != vt.CursorBar || !cur.Blink {
		t.Fatalf("cursor = %+v, want a blinking bar", cur)
	}
	_, bg, _ := sc.DefaultColors()
	want, _ := vt.ParseColor("#010203")
	if bg != want {
		t.Fatalf("background = %+v, want %+v", bg, want)
	}
	if !sc.TakeDamage().Full {
		t.Fatal("applying the theme did not mark the screen fully damaged")
	}
}

// TestBuildReloadOptionsRejectsInvalidTheme proves a theme that cannot be
// applied is rejected while building the reload, before any live pane is
// touched. This is what lets a failed reload leave the old settings in place.
func TestBuildReloadOptionsRejectsInvalidTheme(t *testing.T) {
	cfg := config.Default()
	cfg.Theme.Foreground = "not-a-color"
	if _, err := buildReloadOptions(cfg, ""); err == nil {
		t.Fatal("buildReloadOptions accepted a theme that cannot apply")
	}

	// A malformed palette entry is rejected by the same scratch-screen check.
	cfg = config.Default()
	cfg.Theme.Palette[0] = "not-a-color"
	if _, err := buildReloadOptions(cfg, ""); err == nil {
		t.Fatal("buildReloadOptions accepted an invalid palette entry")
	}
}

// TestBuildReloadOptionsSelectionTracksConfig covers the reload path for
// [theme] selection: an explicit override wins, and commenting it out falls
// back to the selected theme's selection color.
func TestBuildReloadOptionsSelectionTracksConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	explicit := "[theme]\nname = \"Homebrew\"\nselection = \"#ff0000\"\n"
	write(explicit)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	ro, err := buildReloadOptions(cfg, path)
	if err != nil {
		t.Fatal(err)
	}
	red := vt.RGBColor(0xff, 0, 0)
	if ro.SelectionColor != red {
		t.Fatalf("explicit reload selection = %+v, want %+v", ro.SelectionColor, red)
	}

	// Commenting the override out must reload the theme's own selection.
	write("[theme]\nname = \"Homebrew\"\n# selection = \"#ff0000\"\n")
	cfg, err = config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	ro, err = buildReloadOptions(cfg, path)
	if err != nil {
		t.Fatal(err)
	}
	want := cfg.Theme.SelectionColor()
	if ro.SelectionColor != want {
		t.Fatalf("reloaded selection = %+v, want theme selection %+v", ro.SelectionColor, want)
	}
	if want == red {
		t.Fatal("test theme did not provide a distinct fallback selection")
	}
}

func TestBuildOptionsRejectsBadKeybinding(t *testing.T) {
	cfg := config.Default()
	cfg.Keybindings = map[string]any{"cmd+x": "explode"}
	if _, err := buildUIOptions(cfg, ""); err == nil {
		t.Fatal("buildUIOptions accepted an invalid action")
	}
	if _, err := buildReloadOptions(cfg, ""); err == nil {
		t.Fatal("buildReloadOptions accepted an invalid action")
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
