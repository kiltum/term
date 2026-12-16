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
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"gioui.org/app"
	"gioui.org/unit"

	"github.com/kiltum/term/icon"
	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/clientipc"
	"github.com/kiltum/term/internal/clientui"
	"github.com/kiltum/term/internal/config"
	"github.com/kiltum/term/internal/corecmd"
	"github.com/kiltum/term/internal/diag"
	"github.com/kiltum/term/internal/fonts"
	"github.com/kiltum/term/internal/keybind"
	"github.com/kiltum/term/internal/launch"
	"github.com/kiltum/term/internal/platform"
	"github.com/kiltum/term/internal/presentation"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/remote"
	"github.com/kiltum/term/internal/render"
	"github.com/kiltum/term/internal/termcli"
	"github.com/kiltum/term/internal/themes"
	"github.com/kiltum/term/internal/version"
	"github.com/kiltum/term/internal/workerproc"
	"github.com/kiltum/term/vt"
)

func main() {
	startupStart := time.Now()
	diag.Install()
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
		if err := remote.RunProxy(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "term remote-proxy: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "__core" {
		if err := corecmd.Run(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "term core: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "__takeover" {
		if err := corecmd.Takeover(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "term takeover: %v\n", err)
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
	if len(os.Args) > 1 && os.Args[1] == "cp" {
		if err := termcli.Cp(os.Args[2:]); err != nil && !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(os.Stderr, "term cp: %v\n", err)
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
	if len(os.Args) > 1 && os.Args[1] == "rename" {
		if len(os.Args) > 2 && (os.Args[2] == "-h" || os.Args[2] == "--help") {
			renameUsage(os.Stdout)
			return
		}
		if err := runRename(os.Args[2:]); err != nil && !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(os.Stderr, "term rename: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "input-source" {
		if err := runInputSource(os.Args[2:]); err != nil && !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(os.Stderr, "term input-source: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "tui" {
		if err := termcli.TUI(os.Args[2:]); err != nil && !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(os.Stderr, "term tui: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && (os.Args[1] == "install-cli" || os.Args[1] == "uninstall-cli") {
		install := os.Args[1] == "install-cli"
		var err error
		if install {
			err = runInstallCLI(os.Args[2:])
		} else {
			err = runUninstallCLI(os.Args[2:])
		}
		if err != nil && !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(os.Stderr, "term %s: %v\n", os.Args[1], err)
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
	theme := flag.String("theme", "", "theme name or file for this run only (see -list-themes)")
	dumpConfig := flag.Bool("dump-config", false, "print the effective configuration and exit")
	listThemes := flag.Bool("list-themes", false, "list the embedded theme names and exit")
	listFonts := flag.Bool("list-fonts", false, "list monospaced font families and exit")
	fontVerbose := flag.Bool("v", false, "with -list-fonts: show styles, path and coverage")
	fontJSON := flag.Bool("json", false, "with -list-fonts: print JSON")
	fontAny := flag.Bool("any", false, "with -list-fonts: match any requested script (default: all)")
	fontChars := flag.String("chars", "", "with -list-fonts: require these characters")
	fontLatin := flag.Bool("latin", false, "with -list-fonts: require Latin coverage")
	fontCyrillic := flag.Bool("cyrillic", false, "with -list-fonts: require Cyrillic coverage")
	fontGreek := flag.Bool("greek", false, "with -list-fonts: require Greek coverage")
	fontHebrew := flag.Bool("hebrew", false, "with -list-fonts: require Hebrew coverage")
	fontArabic := flag.Bool("arabic", false, "with -list-fonts: require Arabic coverage")
	fontDevanagari := flag.Bool("devanagari", false, "with -list-fonts: require Devanagari coverage")
	fontThai := flag.Bool("thai", false, "with -list-fonts: require Thai coverage")
	var fontScripts stringListFlag
	flag.Var(&fontScripts, "script", "with -list-fonts: required script (repeatable)")
	sshHost := flag.String("ssh", "", "attach to a core on a remote host over SSH")
	readOnly := flag.Bool("read-only", false, "attach as an observer (no input or resize); needs a session id")
	destroy := flag.Bool("destroy", false, "destroy the attached session when the attach ends; needs a session id")
	sshPort := flag.Int("ssh-port", 0, "remote SSH port (0 = ssh config)")
	jump := flag.String("J", "", "ssh ProxyJump host(s), like ssh -J")
	remoteTerm := flag.String("remote-term", "term-headless", "remote headless executable or path")
	remoteConfig := flag.String("remote-config", "", "remote core config path")
	forceGL := flag.Bool("opengl", false, "macOS: force the OpenGL renderer (fallback for VMs without Metal)")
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
	if *listFonts {
		names := make([]string, 0, 8)
		for _, s := range []struct {
			name string
			set  bool
		}{
			{"latin", *fontLatin},
			{"cyrillic", *fontCyrillic},
			{"greek", *fontGreek},
			{"hebrew", *fontHebrew},
			{"arabic", *fontArabic},
			{"devanagari", *fontDevanagari},
			{"thai", *fontThai},
		} {
			if s.set {
				names = append(names, s.name)
			}
		}
		names = append(names, fontScripts...)
		names = append(names, flag.Args()...)
		if err := runListFonts(fontListOptions{
			scripts: names,
			chars:   *fontChars,
			verbose: *fontVerbose,
			asJSON:  *fontJSON,
			any:     *fontAny,
		}); err != nil {
			fmt.Fprintf(os.Stderr, "term: %v\n", err)
			os.Exit(1)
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
	if *jump != "" {
		sshArgs = append([]string{"-J", *jump}, sshArgs...)
	}
	if strings.HasPrefix(*sshHost, "-") {
		fmt.Fprintf(os.Stderr, "term: --ssh needs the host right after it (got %q); put ssh flags like -J before --ssh, or use --ssh=host\n", *sshHost)
		os.Exit(2)
	}
	if flag.NArg() > 0 {
		// `term attach --ssh host 3`, `term attach --read-only 3` and
		// `term --ssh host 3` put the session id after flags; accept that form
		// as well as the positional one.
		if (remoteMode || attachRequested) && attachID == 0 && flag.NArg() == 1 {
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

	if *destroy {
		if !attachRequested && !remoteMode {
			fmt.Fprintln(os.Stderr, "term: -destroy needs attach or --ssh")
			os.Exit(2)
		}
		if attachID == 0 {
			fmt.Fprintln(os.Stderr, "term: -destroy needs a session id")
			os.Exit(2)
		}
	}

	if (attachRequested || remoteMode) && os.Getenv("TERM_PROGRAM") == "term" {
		if srcSession, srcPane, srcCore, ok := paneIdentity(); ok {
			req := clientipc.Request{
				SourceSession: srcSession,
				SourcePane:    srcPane,
				SourceCore:    srcCore,
				ReadOnly:      *readOnly,
				Destroy:       *destroy,
				Target: clientipc.Target{
					Session: attachID,
					Remote:  remoteMode,
				},
			}
			if remoteMode {
				req.Target.Host = *sshHost
				req.Target.Port = *sshPort
				req.Target.Term = *remoteTerm
				req.Target.Config = *remoteConfig
				req.Target.SSHArgs = sshArgs
				req.Target.SSHEnv = sshEnv
			}
			if resp, claimed := clientipc.Try(req); claimed {
				if resp.Status == clientipc.StatusOK {
					return
				}
				fmt.Fprintf(os.Stderr, "term attach: %s\n", resp.Error)
				os.Exit(1)
			}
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

	cfg, err := config.LoadWithTheme(*configPath, *theme)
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
		path := config.ResolvePath(*configPath)
		if *configPath != "" {
			fmt.Print(config.DumpForExplicit(cfg, path))
		} else {
			fmt.Print(config.DumpFor(cfg, path))
		}
		return
	}

	// macOS without a Metal device (most GPU-less VMs) runs the OpenGL build
	// next to this binary; -opengl forces it. On success this never returns.
	if needsGLFallback(*forceGL) {
		if err := execGL(); err != nil {
			fmt.Fprintf(os.Stderr, "term: %v\n", err)
			os.Exit(1)
		}
	}

	// The application menu's "Install Command Line Tool…" runs the same
	// installer as `term install-cli`; the item is added by the first window.
	platform.SetInstallCLIHandler(installCLIFromMenu)

	// Holding a character key must repeat into the terminal, not open macOS's
	// accented-variants picker. The setting is per application and must be in
	// place before the input context starts.
	platform.DisablePressAndHold()

	slog.Debug("startup: config loaded", "elapsed", time.Since(startupStart))
	opts, err := buildUIOptions(cfg, *configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "term: %v\n", err)
		os.Exit(1)
	}
	slog.Debug("startup: presentation ready", "elapsed", time.Since(startupStart))

	reloadCh := make(chan presentation.Options, 1)
	reloadRequests := make(chan struct{}, 1)
	go watchPresentation(*configPath, *fontSize, *theme, reloadCh)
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
			ReadOnly:       *readOnly,
			Destroy:        *destroy,
			Picker:         attachRequested || remoteMode,
			Remote:         remoteMode,
			UI:             opts,
			Reload:         reloadCh,
			ReloadRequests: reloadRequests,
			ReloadConfig: func() (presentation.Options, error) {
				return buildPresentation(*configPath, *fontSize, *theme)
			},
		}
		remoteTarget := remote.Target{
			Host: *sshHost, Port: *sshPort, Term: *remoteTerm,
			Config: *remoteConfig, SSHArgs: sshArgs, Env: sshEnv,
		}
		if remoteMode {
			runOpts.RemoteTarget = clientipc.Target{
				Remote: true, Host: *sshHost, Port: *sshPort, Term: *remoteTerm,
				Config: *remoteConfig, SSHArgs: sshArgs, SSHEnv: sshEnv,
			}
		}
		remoteConnect := func(t remote.Target) clientui.ConnectFunc {
			return func(hello protocol.Hello) (*client.Conn, error) {
				return remote.Connect(context.Background(), t, hello)
			}
		}
		if remoteMode {
			runOpts.Connect = remoteConnect(remoteTarget)
			runOpts.ConnectTarget = func(t clientipc.Target) (clientui.ConnectFunc, error) {
				if !t.Remote {
					return nil, errors.New("in-window attach to a local session is not available in a remote window")
				}
				return remoteConnect(remote.Target{
					Host: t.Host, Port: t.Port, Term: t.Term, Config: t.Config,
					SSHArgs: t.SSHArgs, Env: t.SSHEnv,
				}), nil
			}
		} else {
			corePath, stop, err := ensureCoreForLaunch(*configPath, *theme, *execCmd, flag.Args(), attachID)
			if err != nil {
				errCh <- err
				return
			}
			defer stop()
			runOpts.CorePath = corePath
			if *execCmd == "" {
				// With quit-on-last-close = false this process stays alive after
				// the core exits with its last session; a Dock click must be
				// able to start a new core.
				runOpts.EnsureCore = func() error {
					_, err := launch.EnsureCoreWithTheme(*configPath, *theme)
					return err
				}
			}
			runOpts.ConnectTarget = func(t clientipc.Target) (clientui.ConnectFunc, error) {
				if t.Remote {
					return remoteConnect(remote.Target{
						Host: t.Host, Port: t.Port, Term: t.Term, Config: t.Config,
						SSHArgs: t.SSHArgs, Env: t.SSHEnv,
					}), nil
				}
				return func(hello protocol.Hello) (*client.Conn, error) {
					return client.Dial(corePath, hello)
				}, nil
			}
		}
		errCh <- clientui.Run(runOpts)
	}()
	go func() {
		err := <-errCh
		if err != nil {
			// The startup probe can miss an environment where Metal exists but
			// context creation fails; give the OpenGL build one chance then.
			if runtime.GOOS == "darwin" && os.Getenv(glActiveEnv) == "" &&
				strings.Contains(err.Error(), "metal:") {
				if execErr := execGL(); execErr == nil {
					return // replaced by the OpenGL build
				}
			}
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
		BroadcastBorderColor: mustColor(cfg.Broadcast.Color),
		BroadcastBorderWidth: unit.Dp(cfg.Broadcast.Width),
		AttachNewWindow:      !cfg.Window.AttachInPlace,
		KeepRunning:          !cfg.Window.QuitOnLastClose,
		Opacity:              float32(cfg.Window.Opacity),
		Background:           background,
		ClipboardOSC52:       cfg.Clipboard.OSC52,
		NotificationsEnabled: cfg.Notifications.Enabled,
		BellSound:            cfg.Bell.Sound,
		BellVisual:           cfg.Bell.Visual,
		PasteWarn:            cfg.Paste.Warn,
		PasteMaxBytes:        cfg.Paste.MaxBytes,
		SelectionColor:       cfg.Theme.SelectionColor(),
		CursorStyle:          cursorStyle(cfg.Cursor.Style),
		CursorBlink:          cfg.Cursor.Blink,
		Palette:              paletteFromTheme(cfg.Theme.Palette),
		CursorColor:          mustColor(cfg.Theme.Cursor),
		CursorLayoutColors:   layoutColors(cfg.Cursor.LayoutColors),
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
			WidthMode:        cfg.TabBar.Width,
			MaxWidth:         unit.Dp(cfg.TabBar.MaxWidth),
			DelimiterSize:    unit.Dp(cfg.TabBar.DelimiterSize),
			Foreground:       mustColor(cfg.TabBar.Colors.Foreground),
			Background:       mustColor(cfg.TabBar.Colors.Background),
			ActiveBackground: mustColor(cfg.TabBar.Colors.ActiveBackground),
			Accent:           mustColor(cfg.TabBar.Colors.Accent),
			Delimiter:        mustColor(cfg.TabBar.Colors.Delimiter),
		},
	}, nil
}

// applyCLIFontSize applies -font-size and revalidates the configuration so an
// out-of-range override fails like the equivalent config value.
func applyCLIFontSize(cfg *config.Config, size int) error {
	if size == 0 {
		return cfg.Validate()
	}
	before := cfg.FontSize
	cfg.FontSize = size
	if err := cfg.Validate(); err != nil {
		cfg.FontSize = before
		return err
	}
	return nil
}

// paneIdentity reads the session and pane exported by the core for a shell
// running in a term pane.
func paneIdentity() (protocol.SessionID, protocol.PaneID, string, bool) {
	core := os.Getenv("TERM_CORE_SOCKET")
	if core == "" {
		return 0, 0, "", false
	}
	sid, err := strconv.ParseUint(os.Getenv("TERM_SESSION_ID"), 10, 64)
	if err != nil || sid == 0 {
		return 0, 0, "", false
	}
	pid, err := strconv.ParseUint(os.Getenv("TERM_PANE_ID"), 10, 64)
	if err != nil || pid == 0 {
		return 0, 0, "", false
	}
	return protocol.SessionID(sid), protocol.PaneID(pid), core, true
}

// ensureCoreForLaunch returns the core socket this UI process should use.
// A normal launch uses the per-user core. -e is a run-to-completion command:
// it gets a private runtime directory and ephemeral core whose session config
// is that command, so it never mixes with the user's persistent sessions.
func ensureCoreForLaunch(configPath, theme, execCmd string, execArgs []string, attachID protocol.SessionID) (string, func(), error) {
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
		path, err := launch.EnsureCoreWithTheme(configPath, theme)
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
	path, stop, err := launch.EnsureCoreCommandWithTheme(configPath, theme, execCmd, execArgs)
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

// layoutColors resolves the per-input-source cursor colors. Values were
// validated at config load, so unparsable entries are skipped.
func layoutColors(specs map[string]string) map[string]vt.Color {
	if len(specs) == 0 {
		return nil
	}
	out := make(map[string]vt.Color, len(specs))
	for id, spec := range specs {
		if c, ok := vt.ParseColor(spec); ok {
			out[id] = c
		}
	}
	return out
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

func configDir(path string) string {
	// ResolvePath picks the legacy Application Support file when it is the
	// config actually in use, so relative font paths sit next to it.
	path = config.ResolvePath(path)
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

// stringListFlag collects a repeatable string flag.
type stringListFlag []string

func (s *stringListFlag) String() string { return strings.Join(*s, " ") }
func (s *stringListFlag) Set(v string) error {
	*s = append(*s, v)
	return nil
}
