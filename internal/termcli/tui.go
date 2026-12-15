package termcli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/config"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/remote"
	"github.com/kiltum/term/internal/tui"
)

// TUIUsage writes `term tui` help.
func TUIUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, `Usage: term tui [--ssh host] [session-id]

Attach to a session with the text-mode client, drawn with ANSI escapes in the
current terminal. Use it where the graphical client cannot run: servers over
SSH, serial or air-gapped paths, terminals without a GPU, low-memory machines.
It renders the live screen of the session's active pane; inline images,
mouse selection and scrollback browsing are not available. Ctrl+Q detaches
without touching the session.

With several sessions it shows a picker: ↑/↓ (or j/k) move, Enter attaches,
n creates a new session and q quits. On a shared-session core a session
already controlled by another client (for example a GUI window elsewhere)
accepts an input-only attachment so typing works without changing geometry;
an older core falls back to read-only with a banner.

  term tui                         picker, a single session, or a new one
  term tui 3                       a specific local session
  term tui --ssh me@dev             a session on the remote core
  term tui -J jump --ssh me@dev 3   through a ProxyJump hop

With --ssh, ssh flags go before it. ssh may prompt for a password, one-time
code or host key when a terminal is available.

`)
}

// TUI implements `term tui`.
func TUI(args []string) error {
	fs := flag.NewFlagSet("tui", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() { TUIUsage(fs.Output()) }
	configPath := fs.String("config", "", "core config file")
	sshHost := fs.String("ssh", "", "attach to a core on a remote host over SSH")
	sshPort := fs.Int("ssh-port", 0, "remote SSH port (0 = ssh config)")
	jump := fs.String("J", "", "ssh ProxyJump host(s), like ssh -J")
	remoteTerm := fs.String("remote-term", "term-headless", "remote headless executable or path")
	remoteConfig := fs.String("remote-config", "", "remote core config path")
	var sshArgs stringListFlag
	var sshEnv envFlags
	fs.Var(&sshArgs, "ssh-arg", "extra ssh argument (repeatable)")
	fs.Var(&sshEnv, "ssh-env", "remote environment KEY=VALUE (repeatable)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *jump != "" {
		sshArgs = append([]string{"-J", *jump}, sshArgs...)
	}
	if strings.HasPrefix(*sshHost, "-") {
		return fmt.Errorf("--ssh needs the host right after it (got %q); put ssh flags like -J before --ssh, or use --ssh=host", *sshHost)
	}
	var sid protocol.SessionID
	if fs.NArg() > 0 {
		id, err := ParseSessionID(fs.Arg(0))
		if err != nil {
			if *sshHost != "" {
				return fmt.Errorf("%w; list remote sessions with term ls --ssh %s", err, *sshHost)
			}
			return err
		}
		sid = id
	}
	if fs.NArg() > 1 {
		return errors.New("usage: term tui [--ssh host] [session-id]")
	}
	opts := tui.Options{SessionID: sid, ConfigPath: *configPath}
	// Paste policy is client presentation config; remote runs still use the
	// local config file when one is available.
	if cfg, err := config.Load(*configPath); err == nil {
		warn := cfg.Paste.Warn
		opts.PasteWarn = &warn
		opts.PasteMaxBytes = cfg.Paste.MaxBytes
	}
	if *sshHost != "" {
		target := remote.Target{
			Host: *sshHost, Port: *sshPort, Term: *remoteTerm,
			Config: *remoteConfig, SSHArgs: sshArgs, Env: sshEnv,
		}
		opts.Connect = func(hello protocol.Hello) (*client.Conn, error) {
			return remote.Connect(context.Background(), target, hello)
		}
	}
	return tui.Run(opts)
}
