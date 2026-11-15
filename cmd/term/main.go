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

	"github.com/kiltum/term/internal/config"
	"github.com/kiltum/term/internal/fonts"
	"github.com/kiltum/term/internal/keybind"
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
	if *fontSize > 0 {
		cfg.FontSize = *fontSize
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

	opts := ui.Options{
		Title:                cfg.Window.Title,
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
		LineHeight:           cfg.LineHeight,
		SessionLabel:         "term",
		Keybindings:          bindings,
		SearchCase:           cfg.Search.Case,
	}

	var (
		wg       sync.WaitGroup
		errMu    sync.Mutex
		firstErr error
	)
	startWindow := func(execCmd string, execArgs []string) {
		defer wg.Done()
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
		wg.Add(1)
		go startWindow("", nil)
	}

	wg.Add(1)
	go startWindow(*execCmd, flag.Args())
	go func() {
		wg.Wait()
		errMu.Lock()
		failed := firstErr != nil
		errMu.Unlock()
		if failed {
			os.Exit(1)
		}
		os.Exit(0)
	}()

	// Terminate cleanly on an interrupt or hangup: close every window, which
	// runs each session's Close. A second signal exits immediately in case a
	// cleanup path is wedged.
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		sig := <-signals
		slog.Debug("signal", "signal", sig)
		ui.CloseAllWindows()
		<-signals
		os.Exit(1)
	}()

	app.Main()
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
	name, args := shellCommand(execCmd, execArgs, cfg.Shell)
	cwd, _ := os.Getwd()
	if cfg.Shell.WorkingDirectory != "" {
		cwd = cfg.Shell.WorkingDirectory
	}
	sess, err := session.Start(session.Config{
		Name: name,
		Args: args,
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
	if err != nil {
		return fmt.Errorf("session: %w", err)
	}
	return ui.Run(sess, opts)
}

// resolveFont loads the configured font, or returns the zero Face for the
// embedded default. Relative font files are resolved against the config file.
func resolveFont(cfg config.Config, configPath string) (fonts.Face, error) {
	if cfg.FontFamily == "" && cfg.FontFile == "" {
		// Both empty selects the embedded Go Mono in the renderer.
		return fonts.Face{}, nil
	}
	file := cfg.FontFile
	if file != "" && !filepath.IsAbs(file) {
		file = filepath.Join(configDir(configPath), file)
	}
	face, err := fonts.Resolve(cfg.FontFamily, file, cfg.FontIndex)
	if err != nil {
		return fonts.Face{}, fmt.Errorf("font: %w", err)
	}
	return face, nil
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
