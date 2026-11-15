// Command term is a terminal emulator with a headless VT core and a Gio UI.
package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gioui.org/app"
	"gioui.org/unit"

	"github.com/kiltum/term/internal/config"
	"github.com/kiltum/term/internal/fonts"
	"github.com/kiltum/term/internal/session"
	"github.com/kiltum/term/internal/ui"
	"github.com/kiltum/term/vt"
)

// version is overridden at build time:
//
//	go build -ldflags "-X main.version=$(git describe --tags --always --dirty)"
var version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "print version and exit")
	execCmd := flag.String("e", "", "command to run instead of the login shell")
	configPath := flag.String("config", "", "config file (default: user config dir/term/config.toml)")
	fontSize := flag.Int("font-size", 0, "font size in sp (overrides config)")
	dumpConfig := flag.Bool("dump-config", false, "print the effective configuration and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("term %s\n", version)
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

	font, err := resolveFont(cfg, *configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "term: %v\n", err)
		os.Exit(1)
	}

	name, args := shellCommand(*execCmd, cfg.Shell)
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
		fmt.Fprintf(os.Stderr, "term: %v\n", err)
		os.Exit(1)
	}

	go func() {
		err := ui.Run(sess, ui.Options{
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
			FontData:             font.Data,
			FontIndex:            font.Index,
			LineHeight:           cfg.LineHeight,
			SessionLabel:         "term",
		})
		if err != nil {
			slog.Error("ui", "err", err)
			os.Exit(1)
		}
		os.Exit(0)
	}()

	app.Main()
}

// resolveFont loads the configured font, or returns the zero Face for the
// embedded default. Relative font files are resolved against the config file.
func resolveFont(cfg config.Config, configPath string) (fonts.Face, error) {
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

func shellCommand(execCmd string, cfg config.Shell) (string, []string) {
	if execCmd != "" {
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
