// Command term is a terminal emulator with a headless VT core and a Gio UI.
package main

import (
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"

	"gioui.org/app"
	"gioui.org/unit"

	"github.com/kiltum/term/icon"
	"github.com/kiltum/term/internal/config"
	"github.com/kiltum/term/internal/fonts"
	"github.com/kiltum/term/internal/keybind"
	"github.com/kiltum/term/internal/platform"
	"github.com/kiltum/term/internal/render"
	"github.com/kiltum/term/internal/session"
	"github.com/kiltum/term/internal/themes"
	"github.com/kiltum/term/internal/ui"
	"github.com/kiltum/term/vt"
)

// version is overridden at build time:
//
//	go build -ldflags "-X main.version=$(git describe --tags --always --dirty)"
var version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "print version and exit")
	execCmd := flag.String("e", "", "command to run instead of the login shell (remaining args are argv; use -- before flag-like args)")
	configPath := flag.String("config", "", "config file (default: user config dir/term/config.toml)")
	fontSize := flag.Int("font-size", 0, "font size in sp (overrides config)")
	dumpConfig := flag.Bool("dump-config", false, "print the effective configuration and exit")
	listThemes := flag.Bool("list-themes", false, "list the embedded theme names and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("term %s\n", version)
		return
	}
	if *listThemes {
		for _, name := range themes.Names() {
			fmt.Println(name)
		}
		return
	}

	if os.Getenv("TERM_DEBUG") != "" {
		slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug})))
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "term: %v\n", err)
		os.Exit(1)
	}
	if err := applyCLIFontSize(&cfg, *fontSize); err != nil {
		// A value from -font-size must meet the same rules as one from the
		// config file; do not let it through to the renderer's clamp.
		fmt.Fprintf(os.Stderr, "term: %v\n", err)
		os.Exit(1)
	}
	if *dumpConfig {
		fmt.Print(config.Dump(cfg))
		return
	}

	table, err := cfg.BindingTable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "term: %v\n", err)
		os.Exit(1)
	}
	bindings, err := keybind.ParseTable(table)
	if err != nil {
		fmt.Fprintf(os.Stderr, "term: %v\n", err)
		os.Exit(1)
	}

	font, err := resolveFont(cfg, *configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "term: %v\n", err)
		os.Exit(1)
	}
	// Tab labels inherit the terminal font unless the [tabbar] section names
	// its own family or file.
	tabFont := font
	if cfg.TabBar.FontFamily != "" || cfg.TabBar.FontFile != "" {
		tabFont, err = resolveFontParts(cfg.TabBar.FontFamily, cfg.TabBar.FontFile, cfg.TabBar.FontIndex, *configPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "term: tabbar font: %v\n", err)
			os.Exit(1)
		}
	}
	fallbackFaces, err := fonts.Fallbacks(cfg.FallbackFonts, cfg.FontFallback)
	if err != nil {
		fmt.Fprintf(os.Stderr, "term: %v\n", err)
		os.Exit(1)
	}
	fallbackFonts := make([]render.FallbackFont, len(fallbackFaces))
	for i, face := range fallbackFaces {
		fallbackFonts[i] = render.FallbackFont{Data: face.Data, Index: face.Index}
	}
	if cfg.EmojiFont != "" {
		if _, err := fonts.Resolve(cfg.EmojiFont, "", 0); err != nil {
			fmt.Fprintf(os.Stderr, "term: emoji-font: %v\n", err)
			os.Exit(1)
		}
	}
	slog.Debug("font fallbacks", "count", len(fallbackFonts))

	opts := ui.Options{
		Title:                cfg.Window.Title,
		AppIcon:              icon.PNG,
		FontSize:             unit.Sp(cfg.FontSize),
		Width:                unit.Dp(cfg.Window.Width),
		Height:               unit.Dp(cfg.Window.Height),
		ClipboardOSC52:       cfg.Clipboard.OSC52,
		NotificationsEnabled: cfg.Notifications.Enabled,
		BellSound:            cfg.Bell.Sound,
		PasteWarn:            cfg.Paste.Warn,
		SelectionColor:       cfg.Theme.SelectionColor(),
		ScrollMultiplier:     cfg.ScrollMultiplier,
		CopyOnSelect:         cfg.Selection.CopyOnSelect,
		ClearOnCopy:          cfg.Selection.ClearOnCopy,
		SelectionWordChars:   cfg.Selection.WordChars,
		FontData:             font.Data,
		FontIndex:            font.Index,
		FallbackFonts:        fallbackFonts,
		EmojiFont:            cfg.EmojiFont,
		LineHeight:           cfg.LineHeight,
		Ligatures:            cfg.FontLigatures,
		SessionLabel:         "term",
		Keybindings:          bindings,
		SearchCase:           cfg.Search.Case,
		BackgroundColor:      mustColor(cfg.Theme.Background),
		ForegroundColor:      mustColor(cfg.Theme.Foreground),
		TabBar: ui.TabBarOptions{
			FontData:         tabFont.Data,
			FontIndex:        tabFont.Index,
			FontSize:         unit.Sp(cfg.TabBar.FontSize),
			Foreground:       mustColor(cfg.TabBar.Colors.Foreground),
			Background:       mustColor(cfg.TabBar.Colors.Background),
			ActiveBackground: mustColor(cfg.TabBar.Colors.ActiveBackground),
			Accent:           mustColor(cfg.TabBar.Colors.Accent),
		},
	}

	opts.PasteMaxBytes = cfg.Paste.MaxBytes

	var (
		errMu    sync.Mutex
		firstErr error
	)
	group := newWindowGroup()
	// -e is a run-to-completion mode: do not keep a windowless process alive
	// after the command exits, even if the interactive setting says otherwise.
	quitOnLastClose := cfg.Window.QuitOnLastClose || *execCmd != ""

	startWindow := func(execCmd string, execArgs []string) {
		defer group.done()
		err := runWindow(cfg, opts, execCmd, execArgs)
		if !windowFailure(err, execCmd != "") {
			if err != nil {
				// A shell that exits non-zero while the user closes the window is
				// not a terminal failure.
				slog.Debug("window", "err", err)
			}
			return
		}
		slog.Error("window", "err", err)
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		errMu.Unlock()
	}
	opts.NewWindow = func() {
		if group.add() {
			go startWindow("", nil)
		}
	}
	opts.Quit = func() {
		group.quit()
		ui.CloseAllWindows()
	}
	// A Dock click with no visible windows reopens one. The handler is a
	// no-op on platforms without a reopen notification.
	platform.SetReopenHandler(func() {
		if group.addIfIdle() {
			go startWindow("", nil)
		}
	})

	group.add()
	go startWindow(*execCmd, flag.Args())
	go func() {
		for {
			group.waitZero()
			if group.isQuitting() || quitOnLastClose {
				errMu.Lock()
				failed := firstErr != nil
				errMu.Unlock()
				if failed {
					os.Exit(1)
				}
				os.Exit(0)
			}
			// Stay running with no windows until a reopen adds one.
			group.waitWork()
		}
	}()

	// Terminate cleanly on an interrupt or hangup: close every window, which
	// runs each session's Close. A second signal exits immediately in case a
	// cleanup path is wedged.
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		sig := <-signals
		slog.Debug("signal", "signal", sig)
		group.quit()
		ui.CloseAllWindows()
		<-signals
		os.Exit(1)
	}()

	app.Main()
}

// applyCLIFontSize applies the -font-size override and validates the result
// with the same rules as a value from the config file.
func applyCLIFontSize(cfg *config.Config, size int) error {
	if size > 0 {
		cfg.FontSize = size
	}
	return cfg.Validate()
}

// windowGroup counts live windows and wakes the lifecycle goroutine when the
// count reaches zero, a reopen adds work, or a quit is requested. A
// sync.WaitGroup cannot be reused safely when a reopen races its Wait.
type windowGroup struct {
	mu       sync.Mutex
	cond     *sync.Cond
	n        int
	quitting bool
}

func newWindowGroup() *windowGroup {
	g := &windowGroup{}
	g.cond = sync.NewCond(&g.mu)
	return g
}

// add registers a window. It returns false once the app is quitting, so an
// action racing a quit cannot start a new window.
func (g *windowGroup) add() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.quitting {
		return false
	}
	g.n++
	g.cond.Broadcast()
	return true
}

// addIfIdle starts a window only when none is open. It returns false when a
// window already exists or the app is quitting.
func (g *windowGroup) addIfIdle() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.quitting || g.n > 0 {
		return false
	}
	g.n++
	g.cond.Broadcast()
	return true
}

func (g *windowGroup) done() {
	g.mu.Lock()
	if g.n > 0 {
		g.n--
	}
	g.cond.Broadcast()
	g.mu.Unlock()
}

func (g *windowGroup) quit() {
	g.mu.Lock()
	g.quitting = true
	g.cond.Broadcast()
	g.mu.Unlock()
}

func (g *windowGroup) isQuitting() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.quitting
}

// waitZero blocks until no window is open.
func (g *windowGroup) waitZero() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for g.n > 0 {
		g.cond.Wait()
	}
}

// waitWork blocks until a window is open again or a quit is requested.
func (g *windowGroup) waitWork() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for g.n == 0 && !g.quitting {
		g.cond.Wait()
	}
}

// windowFailure reports whether a window's return value should fail the
// process. A child's non-zero exit is propagated only in -e mode: an
// interactive shell exiting normally must not turn into a terminal failure.
func windowFailure(err error, execMode bool) bool {
	if err == nil {
		return false
	}
	var exitErr *exec.ExitError
	if !execMode && errors.As(err, &exitErr) {
		return false
	}
	return true
}

// runWindow starts a PTY session and runs one terminal window until it closes.
// The first window honors -e; windows opened with the new-window action use
// the configured shell.
func runWindow(cfg config.Config, opts ui.Options, execCmd string, execArgs []string) error {
	startSession := func(cmd string, args []string) (*session.Session, error) {
		name, argv := shellCommand(cmd, args, cfg.Shell)
		cwd, _ := os.Getwd()
		if cfg.Shell.WorkingDirectory != "" {
			cwd = cfg.Shell.WorkingDirectory
		}
		return session.Start(session.Config{
			Name: name,
			Args: argv,
			Env:  mergedEnv(cfg.Env),
			Dir:  cwd,
			Cols: 80,
			Rows: 24,
			Init: func(sc *vt.Screen) error {
				sc.SetScrollback(cfg.Scrollback)
				sc.SetCursorStyle(cursorStyle(cfg.Cursor.Style), cfg.Cursor.Blink)
				return cfg.Theme.Apply(sc)
			},
		})
	}
	sess, err := startSession(execCmd, execArgs)
	if err != nil {
		return fmt.Errorf("session: %w", err)
	}
	// New tabs and splits use the configured shell, not -e, which is a
	// run-to-completion command for this window.
	opts.NewSession = func() (*session.Session, error) { return startSession("", nil) }
	opts.ExitOnSessionEnd = execCmd != ""
	return ui.Run(sess, opts)
}

// mustColor parses a validated config color, returning the zero value if the
// caller somehow passed an invalid one.
func mustColor(spec string) vt.Color {
	c, _ := vt.ParseColor(spec)
	return c
}

// resolveFont loads the configured font, or returns the zero Face for the
// embedded default. Relative font files are resolved against the config file.
func resolveFont(cfg config.Config, configPath string) (fonts.Face, error) {
	face, err := resolveFontParts(cfg.FontFamily, cfg.FontFile, cfg.FontIndex, configPath)
	if err != nil {
		return fonts.Face{}, fmt.Errorf("font: %w", err)
	}
	return face, nil
}

// resolveFontParts loads one family/file/index selection. Empty family and
// file select the embedded Go Mono.
func resolveFontParts(family, file string, index int, configPath string) (fonts.Face, error) {
	if family == "" && file == "" {
		return fonts.Face{}, nil
	}
	if file != "" && !filepath.IsAbs(file) {
		file = filepath.Join(configDir(configPath), file)
	}
	return fonts.Resolve(family, file, index)
}

// mergedEnv overlays config values on the current environment.
func mergedEnv(extra map[string]string) []string {
	values := make(map[string]string, len(extra)+32)
	for _, entry := range os.Environ() {
		if i := strings.IndexByte(entry, '='); i > 0 {
			values[entry[:i]] = entry[i+1:]
		}
	}
	for k, v := range extra {
		values[k] = v
	}
	out := make([]string, 0, len(values))
	for k, v := range values {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

func configDir(path string) string {
	if path == "" {
		path = config.DefaultPath()
	}
	if path == "" {
		return "."
	}
	return filepath.Dir(path)
}

func cursorStyle(name string) vt.CursorStyle {
	switch name {
	case "bar":
		return vt.CursorBar
	case "underline":
		return vt.CursorUnderline
	default:
		return vt.CursorBlock
	}
}

// shellCommand resolves the process to start. -e has two compatible forms:
//
//	term -e 'shell command'   runs the value through /bin/sh -c
//	term -e vim file          runs vim with the remaining arguments as argv
//
// The argument form wins when flag.Args() is non-empty (Go's flag package stops
// at the first non-flag argument, so everything after the -e value is argv).
// Flag-like arguments need a "--" separator: term -e vim -- -R file.
func shellCommand(execCmd string, execArgs []string, cfg config.Shell) (string, []string) {
	if execCmd != "" {
		if len(execArgs) > 0 {
			return execCmd, append([]string(nil), execArgs...)
		}
		return "/bin/sh", []string{"-c", execCmd}
	}
	prog := cfg.Program
	if prog == "" {
		prog = os.Getenv("SHELL")
		if prog == "" {
			prog = "/bin/sh"
		}
		if len(cfg.Args) == 0 {
			return prog, []string{"-l"}
		}
	}
	return prog, append([]string(nil), cfg.Args...)
}
