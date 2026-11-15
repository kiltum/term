// Command term is a terminal emulator with a headless VT core and a Gio UI.
package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"

	"gioui.org/app"
	"gioui.org/unit"

	"github.com/kiltum/term/internal/config"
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

	name, args := shellCommand(*execCmd)
	cwd, _ := os.Getwd()
	sess, err := session.Start(session.Config{
		Name: name,
		Args: args,
		Env:  os.Environ(),
		Dir:  cwd,
		Cols: 80,
		Rows: 24,
		Init: func(sc *vt.Screen) error {
			sc.SetScrollback(cfg.Scrollback)
			return cfg.Theme.Apply(sc)
		},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "term: %v\n", err)
		os.Exit(1)
	}

	go func() {
		err := ui.Run(sess, ui.Options{
			Title:                "term",
			FontSize:             unit.Sp(cfg.FontSize),
			Width:                unit.Dp(900),
			Height:               unit.Dp(600),
			ClipboardOSC52:       cfg.Clipboard.OSC52,
			NotificationsEnabled: cfg.Notifications.Enabled,
			BellSound:            cfg.Bell.Sound,
			PasteWarn:            cfg.Paste.Warn,
			SelectionColor:       cfg.Theme.SelectionColor(),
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

func shellCommand(execCmd string) (string, []string) {
	if execCmd != "" {
		return "/bin/sh", []string{"-c", execCmd}
	}
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	return shell, []string{"-l"}
}
