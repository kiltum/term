// Command term is a terminal emulator with a headless VT core and a Gio UI.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"gioui.org/app"
	"gioui.org/unit"

	"github.com/kiltum/term/icon"
	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/clientui"
	"github.com/kiltum/term/internal/config"
	"github.com/kiltum/term/internal/fonts"
	"github.com/kiltum/term/internal/keybind"
	"github.com/kiltum/term/internal/launch"
	"github.com/kiltum/term/internal/presentation"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/remote"
	"github.com/kiltum/term/internal/render"
	"github.com/kiltum/term/internal/server"
	"github.com/kiltum/term/internal/themes"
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
	if len(os.Args) > 1 && os.Args[1] == "__remote-proxy" {
		if err := runRemoteProxy(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "term remote-proxy: %v\n", err)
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
	if len(os.Args) > 1 && os.Args[1] == "ctl" {
		if err := runCtl(os.Args[2:]); err != nil && !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(os.Stderr, "term ctl: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		if err := runMCP(os.Args[2:]); err != nil && !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(os.Stderr, "term mcp: %v\n", err)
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
	if len(os.Args) > 1 && os.Args[1] == "ls" {
		if err := runList(os.Args[2:]); err != nil && !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(os.Stderr, "term ls: %v\n", err)
			os.Exit(1)
		}
		return
	}
	var attachID protocol.SessionID
	attachRequested := false
	if len(os.Args) > 1 && os.Args[1] == "attach" {
		attachRequested = true
		rest := os.Args[2:]
		if len(rest) > 0 && (rest[0] == "-h" || rest[0] == "--help") {
			attachUsage(os.Stdout)
			return
		}
		if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			id, err := parseSessionID(rest[0])
			if err != nil {
				fmt.Fprintf(os.Stderr, "term attach: %v\n", err)
				os.Exit(1)
			}
			attachID = id
			rest = rest[1:]
		}
		// Keep any remaining flags for the normal launch path.
		os.Args = append([]string{os.Args[0]}, rest...)
	}
	showVersion := flag.Bool("version", false, "print version and exit")
	execCmd := flag.String("e", "", "command to run instead of the login shell (remaining args are argv; use -- before flag-like args)")
	configPath := flag.String("config", "", "config file (default: $XDG_CONFIG_HOME/term/config.toml or ~/.config/term/config.toml)")
	fontSize := flag.Int("font-size", 0, "font size in sp (overrides config)")
	dumpConfig := flag.Bool("dump-config", false, "print the effective configuration and exit")
	listThemes := flag.Bool("list-themes", false, "list the embedded theme names and exit")
	sshHost := flag.String("ssh", "", "attach to a core on a remote host over SSH")
	sshPort := flag.Int("ssh-port", 0, "remote SSH port (0 = ssh config)")
	remoteTerm := flag.String("remote-term", "term", "remote term executable or path")
	remoteConfig := flag.String("remote-config", "", "remote core config path")
	var sshArgs stringListFlag
	var sshEnv envFlags
	flag.Var(&sshArgs, "ssh-arg", "extra ssh argument (repeatable)")
	flag.Var(&sshEnv, "ssh-env", "remote environment KEY=VALUE (repeatable)")

	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "help":
			if len(os.Args) == 2 {
				mainUsage(os.Stdout)
				return
			}
			if !commandUsage(os.Args[2], os.Stdout) {
				fmt.Fprintf(os.Stderr, "term: unknown command %q\n\n", os.Args[2])
				mainUsage(os.Stderr)
				os.Exit(2)
			}
			return
		case "-h", "--help":
			mainUsage(os.Stdout)
			return
		}
	}
	flag.Usage = func() { mainUsage(os.Stderr) }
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
	if attachRequested && *execCmd != "" {
		fmt.Fprintln(os.Stderr, "term: -e cannot be combined with attach")
		os.Exit(1)
	}
	remoteMode := *sshHost != ""
	if remoteMode && *execCmd != "" {
		fmt.Fprintln(os.Stderr, "term: -e cannot be combined with --ssh")
		os.Exit(1)
	}
	if flag.NArg() > 0 {
		// `term attach --ssh host 3` and `term --ssh host 3` put the session id
		// after flags; accept that form as well as the positional one.
		if remoteMode && attachID == 0 && flag.NArg() == 1 {
			id, err := parseSessionID(flag.Arg(0))
			if err != nil {
				fmt.Fprintf(os.Stderr, "term: %v\n", err)
				os.Exit(2)
			}
			attachID = id
		} else {
			fmt.Fprintf(os.Stderr, "term: unknown command %q\n\n", flag.Arg(0))
			mainUsage(os.Stderr)
			os.Exit(2)
		}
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

	opts, err := buildUIOptions(cfg, *configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "term: %v\n", err)
		os.Exit(1)
	}

	reloadCh := make(chan presentation.Options, 1)
	reloadRequests := make(chan struct{}, 1)
	go watchPresentation(*configPath, *fontSize, reloadCh)
	// A hangup asks for a manual reload even when watching is disabled.
	go func() {
		signals := make(chan os.Signal, 1)
		signal.Notify(signals, syscall.SIGHUP)
		for range signals {
			select {
			case reloadRequests <- struct{}{}:
			default:
			}
		}
	}()

	errCh := make(chan error, 1)
	go func() {
		runOpts := clientui.Options{
			SessionID:      attachID,
			UI:             opts,
			Reload:         reloadCh,
			ReloadRequests: reloadRequests,
			ReloadConfig: func() (presentation.Options, error) {
				return buildPresentation(*configPath, *fontSize)
			},
		}
		if remoteMode {
			target := remote.Target{
				Host: *sshHost, Port: *sshPort, Term: *remoteTerm,
				Config: *remoteConfig, SSHArgs: sshArgs, Env: sshEnv,
			}
			runOpts.Connect = func(hello protocol.Hello) (*client.Conn, error) {
				return remote.Connect(context.Background(), target, hello)
			}
		} else {
			corePath, stop, err := ensureCoreForLaunch(*configPath, *execCmd, flag.Args(), attachID)
			if err != nil {
				errCh <- err
				return
			}
			defer stop()
			runOpts.CorePath = corePath
		}
		errCh <- clientui.Run(runOpts)
	}()
	go func() {
		err := <-errCh
		if err != nil {
			fmt.Fprintf(os.Stderr, "term: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}()
	// Gio requires app.Main on the main thread. The client's window event loops
	// run in goroutines; new windows stay in this process, so macOS keeps one
	// application entry. When the last window closes, Run returns and the
	// process exits; the per-user core keeps its sessions.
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
func buildUIOptions(cfg config.Config, configPath string) (presentation.Options, error) {
	res, err := resolveUISettings(cfg, configPath)
	if err != nil {
		return presentation.Options{}, err
	}
	background, err := loadBackground(cfg.Background)
	if err != nil {
		return presentation.Options{}, err
	}
	return presentation.Options{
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
		SearchCase:           cfg.Search.Case,
		BackgroundColor:      mustColor(cfg.Theme.Background),
		ForegroundColor:      mustColor(cfg.Theme.Foreground),
		TabBar: presentation.TabBarOptions{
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

// applyCLIFontSize applies -font-size and revalidates the configuration so an
// out-of-range override fails like the equivalent config value.
func applyCLIFontSize(cfg *config.Config, size int) error {
	if size > 0 {
		cfg.FontSize = size
	}
	return cfg.Validate()
}

// ensureCoreForLaunch returns the core socket this UI process should use.
// A normal launch uses the per-user core. -e is a run-to-completion command:
// it gets a private runtime directory and ephemeral core whose session config
// is that command, so it never mixes with the user's persistent sessions.
func ensureCoreForLaunch(configPath, execCmd string, execArgs []string, attachID protocol.SessionID) (string, func(), error) {
	if execCmd == "" {
		if attachID != 0 {
			// An explicit session is only meaningful against an already
			// running core; starting an empty one just to fail would leave a
			// stray process.
			path, live, err := launch.RunningCore()
			if err != nil {
				return "", func() {}, err
			}
			if !live {
				return "", func() {}, fmt.Errorf("no running core; start term first")
			}
			return path, func() {}, nil
		}
		path, err := launch.EnsureCore(configPath)
		return path, func() {}, err
	}
	// A direct /tmp directory keeps the Unix socket path under the macOS
	// 104-byte limit, so transport cannot fall back to the per-user path and
	// accidentally find the persistent core.
	dir, err := os.MkdirTemp("/tmp", "term-exec-")
	if err != nil {
		return "", func() {}, fmt.Errorf("run command: %w", err)
	}
	// transport derives the socket path from the runtime directory, and the
	// core child inherits it.
	if err := os.Setenv("XDG_RUNTIME_DIR", dir); err != nil {
		_ = os.RemoveAll(dir)
		return "", func() {}, fmt.Errorf("run command: %w", err)
	}
	path, stop, err := launch.EnsureCoreCommand(configPath, execCmd, execArgs)
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", func() {}, err
	}
	return path, func() {
		stop()
		_ = os.RemoveAll(dir)
	}, nil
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

// runCore is the hidden headless-core role. It loads only session/worker
// configuration and serves local clients; presentation config belongs to each
// UI client.
func runCore(args []string) error {
	fs := flag.NewFlagSet("__core", flag.ContinueOnError)
	configPath := fs.String("config", "", "config file")
	execCmd := fs.String("exec", "", "run this command instead of the configured shell")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	sess := cfg.SessionSettings()
	prog, progArgs := shellCommand(*execCmd, fs.Args(), sess.Shell)
	dir := startupWorkingDir(sess.Shell.WorkingDirectory, lastWorkingDirectory())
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

// stringListFlag collects a repeatable string flag.
type stringListFlag []string

func (s *stringListFlag) String() string { return strings.Join(*s, " ") }
func (s *stringListFlag) Set(v string) error {
	*s = append(*s, v)
	return nil
}
