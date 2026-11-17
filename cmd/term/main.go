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
	"github.com/kiltum/term/internal/clientui"
	"github.com/kiltum/term/internal/config"
	"github.com/kiltum/term/internal/fonts"
	"github.com/kiltum/term/internal/keybind"
	"github.com/kiltum/term/internal/launch"
	"github.com/kiltum/term/internal/platform"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/render"
	"github.com/kiltum/term/internal/server"
	"github.com/kiltum/term/internal/session"
	"github.com/kiltum/term/internal/themes"
	"github.com/kiltum/term/internal/ui"
	"github.com/kiltum/term/internal/version"
	"github.com/kiltum/term/internal/workerproc"
	"github.com/kiltum/term/vt"
)

func main() {
	// Hidden pane-worker role: the core passes a socketpair as fd 3 and the
	// worker reads WORKER_INIT from it.
	if len(os.Args) > 1 && os.Args[1] == "__worker" {
		f := os.NewFile(3, "worker")
		if f == nil {
			fmt.Fprintln(os.Stderr, "term worker: missing inherited channel")
			os.Exit(1)
		}
		if err := workerproc.Run(f); err != nil {
			fmt.Fprintf(os.Stderr, "term worker: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "__core" {
		if err := runCore(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "term core: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "icat" {
		if err := runICat(os.Args[2:]); err != nil && !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(os.Stderr, "term icat: %v\n", err)
			os.Exit(1)
		}
		return
	}
	showVersion := flag.Bool("version", false, "print version and exit")
	execCmd := flag.String("e", "", "command to run instead of the login shell (remaining args are argv; use -- before flag-like args)")
	configPath := flag.String("config", "", "config file (default: $XDG_CONFIG_HOME/term/config.toml or ~/.config/term/config.toml)")
	fontSize := flag.Int("font-size", 0, "font size in sp (overrides config)")
	dumpConfig := flag.Bool("dump-config", false, "print the effective configuration and exit")
	listThemes := flag.Bool("list-themes", false, "list the embedded theme names and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(version.String())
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

	// A first launch with no flags gets an editable default config. Explicit
	// -config, -e, -font-size and the informational flags leave the user's
	// filesystem alone.
	if flag.NFlag() == 0 {
		if path, created, err := config.EnsureDefault(); err != nil {
			slog.Warn("default config", "err", err)
		} else if created {
			slog.Info("created default config", "path", path)
		}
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

	runtime := loadRuntimeState()
	opts, err := buildUIOptions(cfg, *configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "term: %v\n", err)
		os.Exit(1)
	}

	// The default path is the new core/client architecture. -e and the
	// TERM_LEGACY_UI escape hatch keep the v1 in-process window available
	// while the client reaches feature parity.
	if *execCmd == "" && os.Getenv("TERM_LEGACY_UI") == "" {
		corePath, err := launch.EnsureCore(*configPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "term: %v\n", err)
			os.Exit(1)
		}
		opts.NewWindow = func(string) { go startClientProcess(*configPath) }
		// Gio requires app.Main on the main thread; the window's event loop
		// runs in the clientui goroutine. When that loop returns, exit the
		// process; closing the window never ends the core.
		errCh := make(chan error, 1)
		go func() {
			errCh <- clientui.Run(clientui.Options{CorePath: corePath, UI: opts})
		}()
		go func() {
			err := <-errCh
			if err != nil {
				fmt.Fprintf(os.Stderr, "term: %v\n", err)
				os.Exit(1)
			}
			os.Exit(0)
		}()
		app.Main()
		return
	}

	var (
		errMu    sync.Mutex
		firstErr error
	)
	group := newWindowGroup()
	// -e is a run-to-completion mode: do not keep a windowless process alive
	// after the command exits, even if the interactive setting says otherwise.
	quitOnLastClose := cfg.Window.QuitOnLastClose || *execCmd != ""

	// currentCfg/currentOpts are the template for windows opened after a
	// reload. Reload callbacks update them only after the live window has
	// committed the new settings, so Cmd+N and Dock reopen pick up a reload.
	var settingsMu sync.Mutex
	var currentCfg config.Config
	var currentOpts ui.Options
	var refreshWindowTemplate func(config.Config)
	startWindow := func(execCmd string, execArgs []string, dir string) {
		defer group.done()
		if group.isQuitting() {
			// A quit raced this window's creation. Do not open a window after
			// the process has started closing them.
			return
		}
		settingsMu.Lock()
		windowCfg, windowOpts := currentCfg, currentOpts
		settingsMu.Unlock()
		windowOpts.InitialWorkingDirectory = dir
		windowOpts.OnWorkingDirectory = runtime.setDirectory
		err := runWindow(windowCfg, windowOpts, *configPath, *fontSize, refreshWindowTemplate, execCmd, execArgs)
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
	opts.NewWindow = func(dir string) {
		if dir == "" {
			dir = runtime.lastDirectory()
		}
		if group.add() {
			go startWindow("", nil, dir)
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
			go startWindow("", nil, runtime.lastDirectory())
		}
	})
	refreshWindowTemplate = func(fresh config.Config) {
		newOpts, err := buildUIOptions(fresh, *configPath)
		if err != nil {
			slog.Warn("reload new-window template", "err", err)
			return
		}
		settingsMu.Lock()
		newOpts.NewWindow = currentOpts.NewWindow
		newOpts.Quit = currentOpts.Quit
		currentCfg, currentOpts = fresh, newOpts
		settingsMu.Unlock()
	}
	settingsMu.Lock()
	currentCfg, currentOpts = cfg, opts
	settingsMu.Unlock()

	// Honor [reload] watch without requiring a keypress. The enabled closure
	// reads the latest applied configuration, so a reload can turn watching on
	// or off without restarting the process.
	go watchConfigFile(*configPath, nil, func() bool {
		settingsMu.Lock()
		defer settingsMu.Unlock()
		return currentCfg.Reload.Watch
	}, ui.ReloadAll)

	group.add()
	go startWindow(*execCmd, flag.Args(), runtime.lastDirectory())
	go func() {
		for {
			group.waitZero()
			if group.isQuitting() || quitOnLastClose {
				errMu.Lock()
				failed := firstErr != nil
				errMu.Unlock()
				runtime.flush()
				if failed {
					os.Exit(1)
				}
				os.Exit(0)
			}
			// Stay running with no windows until a reopen adds one.
			group.waitWork()
		}
	}()

	// A hangup reloads configuration in every window; an interrupt or
	// termination still closes every window, which runs each session's Close.
	// A second interrupt exits immediately in case a cleanup path is wedged.
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		for {
			sig := <-signals
			slog.Debug("signal", "signal", sig)
			if sig == syscall.SIGHUP {
				ui.ReloadAll()
				continue
			}
			group.quit()
			ui.CloseAllWindows()
			<-signals
			os.Exit(1)
		}
	}()

	app.Main()
}

// resolvedUISettings is the configuration that startup and a reload must
// resolve identically: keybindings, primary font, tab-bar font, fallback chain
// and the emoji font check.
type resolvedUISettings struct {
	bindings       []keybind.Binding
	font           fonts.Face
	fontBold       fonts.Face
	fontItalic     fonts.Face
	fontBoldItalic fonts.Face
	tabFont        fonts.Face
	fallbackFonts  []render.FallbackFont
}

// resolveUISettings validates and resolves the settings shared by a fresh
// window and a configuration reload.
func resolveUISettings(cfg config.Config, configPath string) (resolvedUISettings, error) {
	var out resolvedUISettings
	table, err := cfg.BindingTable()
	if err != nil {
		return out, err
	}
	out.bindings, err = keybind.ParseTable(table)
	if err != nil {
		return out, err
	}
	out.font, err = resolveFont(cfg, configPath)
	if err != nil {
		return out, err
	}
	autoStyle := cfg.FontFile == ""
	out.fontBold, err = resolveStyleFont(cfg.FontFamilyBold, cfg.FontFamily, autoStyle,
		fonts.StyleBold, "font-family-bold")
	if err != nil {
		return out, err
	}
	out.fontItalic, err = resolveStyleFont(cfg.FontFamilyItalic, cfg.FontFamily, autoStyle,
		fonts.StyleItalic, "font-family-italic")
	if err != nil {
		return out, err
	}
	out.fontBoldItalic, err = resolveStyleFont(cfg.FontFamilyBoldItalic, cfg.FontFamily, autoStyle,
		fonts.StyleBoldItalic, "font-family-bold-italic")
	if err != nil {
		return out, err
	}
	// Tab labels inherit the terminal font unless the [tabbar] section names
	// its own family or file.
	out.tabFont = out.font
	if cfg.TabBar.FontFamily != "" || cfg.TabBar.FontFile != "" {
		out.tabFont, err = resolveFontParts(cfg.TabBar.FontFamily, cfg.TabBar.FontFile, cfg.TabBar.FontIndex, configPath)
		if err != nil {
			return out, fmt.Errorf("tabbar font: %w", err)
		}
	}
	fallbackFaces, err := fonts.Fallbacks(cfg.FallbackFonts, cfg.FontFallback)
	if err != nil {
		return out, err
	}
	out.fallbackFonts = make([]render.FallbackFont, len(fallbackFaces))
	for i, face := range fallbackFaces {
		out.fallbackFonts[i] = render.FallbackFont{Data: face.Data, Index: face.Index}
	}
	if cfg.EmojiFont != "" {
		if _, err := fonts.Resolve(cfg.EmojiFont, "", 0); err != nil {
			return out, fmt.Errorf("emoji-font: %w", err)
		}
	}
	slog.Debug("font fallbacks", "count", len(out.fallbackFonts))
	return out, nil
}

// resolveInstalledFont resolves a family for OSC 50 and returns its data.
func resolveInstalledFont(family string) ([]byte, int, error) {
	face, err := fonts.Resolve(family, "", 0)
	if err != nil {
		return nil, 0, err
	}
	return face.Data, face.Index, nil
}

// buildUIOptions resolves the configuration into the window options used at
// startup. NewWindow, Quit, NewSession and Reload are attached by the caller.
func buildUIOptions(cfg config.Config, configPath string) (ui.Options, error) {
	res, err := resolveUISettings(cfg, configPath)
	if err != nil {
		return ui.Options{}, err
	}
	background, err := loadBackground(cfg.Background)
	if err != nil {
		return ui.Options{}, err
	}
	return ui.Options{
		Title:                cfg.Window.Title,
		AppIcon:              icon.PNG,
		FontSize:             unit.Sp(cfg.FontSize),
		Width:                unit.Dp(cfg.Window.Width),
		Height:               unit.Dp(cfg.Window.Height),
		Padding:              unit.Dp(cfg.Window.Padding),
		Opacity:              float32(cfg.Window.Opacity),
		Background:           background,
		ClipboardOSC52:       cfg.Clipboard.OSC52,
		NotificationsEnabled: cfg.Notifications.Enabled,
		BellSound:            cfg.Bell.Sound,
		PasteWarn:            cfg.Paste.Warn,
		PasteMaxBytes:        cfg.Paste.MaxBytes,
		SelectionColor:       cfg.Theme.SelectionColor(),
		CursorStyle:          cursorStyle(cfg.Cursor.Style),
		CursorBlink:          cfg.Cursor.Blink,
		Palette:              paletteFromTheme(cfg.Theme.Palette),
		CursorColor:          mustColor(cfg.Theme.Cursor),
		ScrollMultiplier:     cfg.ScrollMultiplier,
		CopyOnSelect:         cfg.Selection.CopyOnSelect,
		ClearOnCopy:          cfg.Selection.ClearOnCopy,
		SelectionWordChars:   cfg.Selection.WordChars,
		FontData:             res.font.Data,
		FontIndex:            res.font.Index,
		FontBold:             styleFont(res.fontBold),
		FontItalic:           styleFont(res.fontItalic),
		FontBoldItalic:       styleFont(res.fontBoldItalic),
		FallbackFonts:        res.fallbackFonts,
		EmojiFont:            cfg.EmojiFont,
		LineHeight:           cfg.LineHeight,
		Ligatures:            cfg.FontLigatures,
		AllowOSCFont:         cfg.FontOSC50,
		ResolveFont:          resolveInstalledFont,
		SessionLabel:         "term",
		Keybindings:          res.bindings,
		Scrollback:           cfg.Scrollback,
		SearchCase:           cfg.Search.Case,
		BackgroundColor:      mustColor(cfg.Theme.Background),
		ForegroundColor:      mustColor(cfg.Theme.Foreground),
		TabBar: ui.TabBarOptions{
			FontData:         res.tabFont.Data,
			FontIndex:        res.tabFont.Index,
			FontSize:         unit.Sp(cfg.TabBar.FontSize),
			Foreground:       mustColor(cfg.TabBar.Colors.Foreground),
			Background:       mustColor(cfg.TabBar.Colors.Background),
			ActiveBackground: mustColor(cfg.TabBar.Colors.ActiveBackground),
			Accent:           mustColor(cfg.TabBar.Colors.Accent),
		},
	}, nil
}

// buildReloadOptions resolves the configuration into the settings a live window
// can adopt. The theme is validated against a scratch screen first, and the
// returned ApplyScreen closure applies the fallible theme before the
// non-failing scrollback and cursor setters. A rejected configuration returns
// before any live pane is touched.
func buildReloadOptions(cfg config.Config, configPath string) (ui.ReloadOptions, error) {
	res, err := resolveUISettings(cfg, configPath)
	if err != nil {
		return ui.ReloadOptions{}, err
	}
	theme := cfg.Theme
	scrollback := cfg.Scrollback
	cursor := cursorStyle(cfg.Cursor.Style)
	blink := cfg.Cursor.Blink
	// Validate the theme against a scratch screen before returning the closure.
	// The live apply then cannot fail for theme reasons, so a bad color is
	// rejected here rather than halfway through mutating the window's panes.
	if err := theme.Apply(vt.New(80, 24)); err != nil {
		return ui.ReloadOptions{}, err
	}
	background, err := loadBackground(cfg.Background)
	if err != nil {
		return ui.ReloadOptions{}, err
	}
	return ui.ReloadOptions{
		Title:                cfg.Window.Title,
		FontSize:             unit.Sp(cfg.FontSize),
		FontData:             res.font.Data,
		FontIndex:            res.font.Index,
		FontBold:             styleFont(res.fontBold),
		FontItalic:           styleFont(res.fontItalic),
		FontBoldItalic:       styleFont(res.fontBoldItalic),
		LineHeight:           cfg.LineHeight,
		Ligatures:            cfg.FontLigatures,
		FallbackFonts:        res.fallbackFonts,
		EmojiFont:            cfg.EmojiFont,
		AllowOSCFont:         cfg.FontOSC50,
		ResolveFont:          resolveInstalledFont,
		ClipboardOSC52:       cfg.Clipboard.OSC52,
		NotificationsEnabled: cfg.Notifications.Enabled,
		BellSound:            cfg.Bell.Sound,
		PasteWarn:            cfg.Paste.Warn,
		PasteMaxBytes:        cfg.Paste.MaxBytes,
		SelectionColor:       theme.SelectionColor(),
		CursorStyle:          cursorStyle(cfg.Cursor.Style),
		CursorBlink:          cfg.Cursor.Blink,
		Palette:              paletteFromTheme(cfg.Theme.Palette),
		CursorColor:          mustColor(cfg.Theme.Cursor),
		SelectionWordChars:   cfg.Selection.WordChars,
		CopyOnSelect:         cfg.Selection.CopyOnSelect,
		ClearOnCopy:          cfg.Selection.ClearOnCopy,
		ScrollMultiplier:     cfg.ScrollMultiplier,
		Scrollback:           &scrollback,
		SearchCase:           cfg.Search.Case,
		SessionLabel:         "term",
		Keybindings:          res.bindings,
		BackgroundColor:      mustColor(theme.Background),
		ForegroundColor:      mustColor(theme.Foreground),
		Padding:              unit.Dp(cfg.Window.Padding),
		Opacity:              float32(cfg.Window.Opacity),
		Background:           background,
		TabBar: ui.TabBarOptions{
			FontData:         res.tabFont.Data,
			FontIndex:        res.tabFont.Index,
			FontSize:         unit.Sp(cfg.TabBar.FontSize),
			Foreground:       mustColor(cfg.TabBar.Colors.Foreground),
			Background:       mustColor(cfg.TabBar.Colors.Background),
			ActiveBackground: mustColor(cfg.TabBar.Colors.ActiveBackground),
			Accent:           mustColor(cfg.TabBar.Colors.Accent),
		},
		ApplyScreen: func(sc *vt.Screen) error {
			// Apply the fallible part first; the setters below cannot fail.
			if err := theme.Apply(sc); err != nil {
				return err
			}
			sc.SetScrollback(scrollback)
			sc.SetCursorStyle(cursor, blink)
			return nil
		},
	}, nil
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
//
// Each window gets its own reload closure so a SIGHUP or the reload-config
// action re-reads the same -config path and re-applies the validated settings
// to that window only.
func runWindow(cfg config.Config, opts ui.Options, configPath string, cliFontSize int, onReload func(config.Config), execCmd string, execArgs []string) error {
	// windowCfg is the configuration new panes in this window use. A successful
	// reload replaces it so a tab or split opened afterwards picks up the new
	// theme, scrollback and cursor settings. Both the reload callback and the
	// session factory run on the window's event loop.
	windowCfg := cfg
	opts.Reload = func() (ui.ReloadOptions, error) {
		fresh, err := config.Load(configPath)
		if err != nil {
			return ui.ReloadOptions{}, err
		}
		if err := applyCLIFontSize(&fresh, cliFontSize); err != nil {
			return ui.ReloadOptions{}, err
		}
		reloaded, err := buildReloadOptions(fresh, configPath)
		if err != nil {
			return ui.ReloadOptions{}, err
		}
		reloaded.OnApplied = func() {
			windowCfg = fresh
			if onReload != nil {
				onReload(fresh)
			}
		}
		return reloaded, nil
	}
	opts.InitialWorkingDirectory = startupWorkingDir(windowCfg.Shell.WorkingDirectory, opts.InitialWorkingDirectory)
	startSession := func(cmd string, args []string, dir string) (*session.Session, error) {
		name, argv := shellCommand(cmd, args, windowCfg.Shell)
		cwd := startupWorkingDir(windowCfg.Shell.WorkingDirectory, dir)
		return session.Start(session.Config{
			Name: name,
			Args: argv,
			Env:  mergedEnv(windowCfg.Env),
			Dir:  cwd,
			Cols: 80,
			Rows: 24,
			Init: func(sc *vt.Screen) error {
				sc.SetScrollback(windowCfg.Scrollback)
				sc.SetCursorStyle(cursorStyle(windowCfg.Cursor.Style), windowCfg.Cursor.Blink)
				return windowCfg.Theme.Apply(sc)
			},
		})
	}
	sess, err := startSession(execCmd, execArgs, opts.InitialWorkingDirectory)
	if err != nil {
		return fmt.Errorf("session: %w", err)
	}
	// New tabs and splits use the configured shell, not -e, which is a
	// run-to-completion command for this window.
	opts.NewSession = func(dir string) (*session.Session, error) { return startSession("", nil, dir) }
	opts.ExitOnSessionEnd = execCmd != ""
	return ui.Run(sess, opts)
}

// mustColor parses a validated config color, returning the zero value if the
// caller somehow passed an invalid one.
func mustColor(spec string) vt.Color {
	c, _ := vt.ParseColor(spec)
	return c
}

// paletteFromTheme builds a 256-color base from the theme's 16 ANSI colors.
func paletteFromTheme(specs []string) vt.Palette {
	p := vt.DefaultPalette()
	for i := 0; i < 16 && i < len(specs); i++ {
		if c, ok := vt.ParseColor(specs[i]); ok {
			p[i] = c
		}
	}
	return p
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

// resolveStyleFont resolves one styled face. An explicit family must provide
// the requested subfamily; a style inferred from the primary family silently
// keeps the primary face when the family has no such style.
func resolveStyleFont(explicit, base string, auto bool, style fonts.Style, option string) (fonts.Face, error) {
	if explicit != "" {
		face, found, err := fonts.ResolveStyle(explicit, "", 0, style)
		if err != nil {
			return fonts.Face{}, fmt.Errorf("%s: %w", option, err)
		}
		if !found {
			return fonts.Face{}, fmt.Errorf("%s: family %q has no %s face", option, explicit, style)
		}
		return face, nil
	}
	if !auto || base == "" {
		return fonts.Face{}, nil
	}
	face, found, err := fonts.ResolveStyle(base, "", 0, style)
	if err != nil {
		return fonts.Face{}, fmt.Errorf("%s: %w", option, err)
	}
	if !found {
		return fonts.Face{}, nil
	}
	return face, nil
}

// styleFont converts a resolved face into a renderer style face, leaving the
// zero value for the embedded default.
func styleFont(face fonts.Face) render.StyleFont {
	if len(face.Data) == 0 {
		return render.StyleFont{}
	}
	return render.StyleFont{Data: face.Data, Index: face.Index}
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

// mergedEnv overlays config values on the current environment. Empty locale
// variables are dropped: a Finder launch inherits LC_CTYPE= and LC_COLLATE=
// from LaunchServices, and bash then prints setlocale warnings at startup.
// When no locale survives, a UTF-8 LANG is derived from the system locale.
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
	for k, v := range values {
		if v == "" && isLocaleKey(k) {
			delete(values, k)
		}
	}
	if values["LC_ALL"] == "" && values["LANG"] == "" && values["LC_CTYPE"] == "" {
		values["LANG"] = defaultLocale()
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
		prog = loginShell()
		if len(cfg.Args) == 0 {
			return prog, []string{"-l"}
		}
	}
	return prog, append([]string(nil), cfg.Args...)
}

// startClientProcess opens another client window as a separate process. The
// new process attaches to the same core (or creates a session if the existing
// ones are controlled), so it does not need the old window group machinery.
func startClientProcess(configPath string) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	args := []string{}
	if configPath != "" {
		args = append(args, "-config", configPath)
	}
	cmd := exec.Command(exe, args...)
	if err := cmd.Start(); err != nil {
		slog.Debug("new window", "err", err)
		return
	}
	_ = cmd.Process.Release()
}

// runCore is the hidden headless-core role. It loads only session/worker
// configuration and serves local clients; presentation config belongs to each
// UI client.
func runCore(args []string) error {
	fs := flag.NewFlagSet("__core", flag.ContinueOnError)
	configPath := fs.String("config", "", "config file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	sess := cfg.SessionSettings()
	prog, progArgs := shellCommand("", nil, sess.Shell)
	dir := sess.Shell.WorkingDirectory
	if dir == "" {
		dir = loadRuntimeState().lastDirectory()
	}
	s, err := server.Start(server.Options{
		CoreVersion: version.Terminal(),
		Session: protocol.WorkerSessionConfig{
			Name:       prog,
			Args:       progArgs,
			Env:        mergedEnv(sess.Env),
			Dir:        dir,
			Scrollback: uint32(sess.Scrollback),
		},
		NewWorker: server.NewProcessWorker,
	})
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	select {
	case <-s.Done():
		return nil
	case <-signals:
		return s.Close()
	}
}
