// Command term-headless is the pure-Go remote/server companion to term.
// It contains the per-user core, pane worker and SSH proxy but no Gio client,
// so it runs on Linux hosts with no X11/Wayland or desktop libraries.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/kiltum/term/internal/corecmd"
	"github.com/kiltum/term/internal/diag"
	"github.com/kiltum/term/internal/remote"
	"github.com/kiltum/term/internal/termcli"
	"github.com/kiltum/term/internal/version"
	"github.com/kiltum/term/internal/workerproc"
)

func main() {
	diag.Install()
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "__worker":
			f := os.NewFile(3, "worker")
			if f == nil {
				fmt.Fprintln(os.Stderr, "term-headless worker: missing inherited channel")
				os.Exit(1)
			}
			if err := workerproc.Run(f); err != nil {
				fmt.Fprintf(os.Stderr, "term-headless worker: %v\n", err)
				os.Exit(1)
			}
			return
		case "__core":
			if err := corecmd.Run(os.Args[2:]); err != nil {
				fmt.Fprintf(os.Stderr, "term-headless core: %v\n", err)
				os.Exit(1)
			}
			return
		case "__takeover":
			if err := corecmd.Takeover(os.Args[2:]); err != nil {
				fmt.Fprintf(os.Stderr, "term-headless takeover: %v\n", err)
				os.Exit(1)
			}
			return
		case "__remote-proxy":
			if err := remote.RunProxy(os.Args[2:]); err != nil {
				fmt.Fprintf(os.Stderr, "term-headless remote-proxy: %v\n", err)
				os.Exit(1)
			}
			return
		case "ls", "list":
			if err := subcommandError(termcli.List(os.Args[2:])); err != nil {
				fmt.Fprintf(os.Stderr, "term-headless ls: %v\n", err)
				os.Exit(1)
			}
			return
		case "rename":
			if err := subcommandError(termcli.Rename(os.Args[2:])); err != nil {
				fmt.Fprintf(os.Stderr, "term-headless rename: %v\n", err)
				os.Exit(1)
			}
			return
		case "cp":
			if err := subcommandError(termcli.Cp(os.Args[2:])); err != nil {
				fmt.Fprintf(os.Stderr, "term-headless cp: %v\n", err)
				os.Exit(1)
			}
			return
		case "ctl":
			if err := subcommandError(termcli.Ctl(os.Args[2:])); err != nil {
				fmt.Fprintf(os.Stderr, "term-headless ctl: %v\n", err)
				os.Exit(1)
			}
			return
		case "mcp":
			if err := subcommandError(termcli.MCP(os.Args[2:])); err != nil {
				fmt.Fprintf(os.Stderr, "term-headless mcp: %v\n", err)
				os.Exit(1)
			}
			return
		case "tui":
			if err := subcommandError(termcli.TUI(os.Args[2:])); err != nil {
				fmt.Fprintf(os.Stderr, "term-headless tui: %v\n", err)
				os.Exit(1)
			}
			return
		case "help", "-h", "--help":
			usage(os.Stdout)
			return
		}
	}
	fs := flag.NewFlagSet("term-headless", flag.ContinueOnError)
	fs.SetOutput(os.Stdout)
	showVersion := fs.Bool("version", false, "print version and exit")
	fs.Usage = func() { usage(os.Stdout) }
	if err := fs.Parse(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		os.Exit(2)
	}
	if *showVersion {
		fmt.Println(version.String())
		return
	}
	usage(os.Stderr)
	os.Exit(2)
}

// subcommandError treats a subcommand's -h/--help as success: the command has
// already printed its usage, so it must not exit as a failure.
func subcommandError(err error) error {
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	return err
}

func usage(w *os.File) {
	_, _ = fmt.Fprint(w, `term-headless — core, worker and SSH proxy without a UI

This binary carries no Gio, X11/Wayland or desktop dependencies. Use it on a
remote machine that should host sessions but not run a graphical client.

Usage:
  term-headless ls [flags]               list local or remote sessions
  term-headless rename <id> <name>       name a session for listings and pickers
  term-headless ctl <command>            headless control CLI (see: ctl help)
  term-headless tui [session-id]         attach in this terminal (text UI)
  term-headless mcp                      stdio MCP server for agents
  term-headless cp [flags] SRC :DST      copy a file to/from a session host
  term-headless __core [-config path]    run the per-user core (normally detached)
  term-headless __worker                 pane worker (spawned by the core)
  term-headless __remote-proxy [-config path]
                                          stdin/stdout SSH proxy used by
                                          "term attach --ssh host"
  term-headless -version                 print version and exit

From a machine with the UI build:
  term attach --ssh host --remote-term term-headless [session-id]
  term ls --ssh host --remote-term term-headless

The core keeps its 0600 Unix socket in a 0700 runtime directory; there is no
network listener. SSH is the only remote transport.
`)
}
