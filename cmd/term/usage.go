package main

import (
	"flag"
	"fmt"
	"io"

	"github.com/kiltum/term/internal/termcli"
)

// mainUsage is the top-level help shown by `term --help`, `term help` and flag
// errors.
func mainUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, `term — GPU-accelerated terminal emulator

Usage:
  term                      start a terminal, or attach to one
  term [--ssh host] [id]    attach to a remote core over SSH
  term attach [--ssh host] [--read-only] [--destroy] [session-id]
                            attach a window to a live local or remote session;
                            --read-only observes without input or resize;
                            --destroy removes the session when the view closes
  term ls [--ssh host]      list live sessions with their names and titles
  term rename [--ssh host] <id> <name>
                            give a session a display name
  term cp [--ssh host] SRC :DST
                            copy a file to or from a session host; a bare ":"
                            uses the session working directory

  With --ssh, ssh flags go before it: term ls -J jump --ssh user@host.
  ssh may prompt for a password, one-time code or host key when a terminal
  is available; scripts should use ssh keys, or pass
  --ssh-arg "-o BatchMode=yes" (as --ssh-arg=-o --ssh-arg=BatchMode=yes).

  On macOS without a Metal GPU (most virtual machines) term runs the OpenGL
  build "term-gl" next to the binary; -opengl forces it.
  term ctl <command>        headless control CLI (see: term ctl help)
  term mcp                  stdio MCP server for local agents
  term mcp help             agent-oriented guide to the MCP tools
  term tui [session-id]     attach in this terminal (text UI, no GPU)
  term input-source         print the active macOS keyboard layout id
  term install-cli          link term and term-headless into PATH
  term uninstall-cli        remove those links
  term icat [flags] <image>...  display images/GIFs inline
  term -list-fonts [flags]      list monospaced fonts with glyph coverage
  term help [command]       show help for a command

Flags:
`)
	printFlagDefaults(w)
	_, _ = fmt.Fprint(w, `
Environment:
  TERM_DEBUG=1              event-loop and core debug logging
  XDG_CONFIG_HOME           config directory (default ~/.config)
  XDG_STATE_HOME            runtime state (default ~/.local/state)
  XDG_RUNTIME_DIR           core socket directory

Examples:
  term                      attach to the newest free session or create one
  term ls                   see session ids and which are attached
  term attach 3             attach a new window to session 3
  term attach --ssh me@dev 1  attach to session 1 on me@dev over SSH
  term ls --ssh me@dev      list that remote machine's sessions
  term ctl new --name build
  term ctl send 3 1 'make test' --enter
  term mcp                  run the MCP server over stdio
  term mcp help             read the guide written for LLM agents
  term cp --ssh me@dev ./build.log :/tmp/   upload to the remote session cwd
  term cp --ssh me@dev :logs/app.log .      download into the current directory
`)
}

func printFlagDefaults(w io.Writer) {
	old := flag.CommandLine.Output()
	flag.CommandLine.SetOutput(w)
	flag.PrintDefaults()
	flag.CommandLine.SetOutput(old)
}

// commandUsage prints help for one named command and reports whether the name
// was known.
func commandUsage(name string, w io.Writer) bool {
	switch name {
	case "ls", "list":
		_, _ = fmt.Fprint(w, `Usage: term ls [--json]

List live sessions with their id, name, terminal title, working directory and
whether a controller (UI window or agent) is attached. Does not start a core.

`)
	case "attach":
		attachUsage(w)
	case "rename":
		renameUsage(w)
	case "cp":
		_, _ = fmt.Fprint(w, `Usage: term cp [--ssh host] SRC :DST

Copy one file between this machine and a session host over the same SSH target
as attach. Write ":path" for the session host side; a bare ":" uses the
session's working directory and the local basename.

  term cp ./build.log :/tmp/      upload
  term cp :logs/app.log ./out/    download

`)
	case "ctl":
		ctlUsage(w)
	case "mcp":
		mcpUsage(w)
	case "tui":
		termcli.TUIUsage(w)
	case "input-source":
		_, _ = fmt.Fprint(w, `Usage: term input-source [--watch]

Print the active macOS keyboard layout's input-source id and localized name.
These ids key [cursor.layout-colors] in the config file:

  [cursor.layout-colors]
  "com.apple.keylayout.US" = "#00ff00"

Add --watch and switch layouts to collect each id. An application's OSC 12
cursor color still wins over the configured layout color.

`)
	case "icat":
		_, _ = fmt.Fprint(w, `Usage: term icat [flags] <image>...

Display PNG/JPEG/GIF images inline through the kitty graphics protocol.
Run "term icat -h" for the flag list.

`)
	case "list-fonts":
		_, _ = fmt.Fprint(w, `Usage: term -list-fonts [script flags] [-script name] [-chars text] [-v|-json]

List installed monospaced font families and, optionally, only those whose
regular face covers a requested script completely. A family is suitable as the
primary font; the normal fallback chain still fills any gaps.

  term -list-fonts                    all monospaced families
  term -list-fonts -cyrillic          Cyrillic-capable families (e.g. "Courier New", not "Courier")
  term -list-fonts -cyrillic -hebrew  both scripts (all requested scripts must be covered)
  term -list-fonts -cyrillic -hebrew -any  either script
  term -list-fonts -chars "ЂђЉљ"       require specific characters
  term -list-fonts -v                 family, styles, path and coverage counts
  term -list-fonts -json              machine-readable output

Scripts: latin, cyrillic, greek, hebrew, arabic, devanagari, thai. Names may
also be passed after the flag or with -script, comma-separated. Coverage uses
a curated core alphabet, not every Unicode code point.

`)
	case "install-cli":
		_, _ = fmt.Fprint(w, `Usage: term install-cli [--dir DIR] [--force]

Symlink term and term-headless from this application bundle into a directory
on your PATH. The default is /usr/local/bin when it is writable, otherwise
~/.local/bin (created on demand; the command prints the PATH line to add).
The installer never runs automatically; also available from the application
menu as "Install Command Line Tool…".

`)
	case "uninstall-cli":
		_, _ = fmt.Fprint(w, `Usage: term uninstall-cli [--dir DIR]

Remove the term and term-headless links that install-cli created, but only
when they point back into this bundle.

`)
	default:
		return false
	}
	return true
}

func attachUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, `Usage: term attach [--ssh host] [--read-only] [--destroy] [session-id]

Open a UI window attached to a live session. With no id, attach to the newest
free session (or create one when every session is already attached). Use
"term ls" to see ids and attached/free status.

When run inside a term pane, the window displaying that pane switches to the
session instead of opening a new window; cmd+alt+w returns to the previous
session. --destroy removes the attached session when that view is closed or
replaced, and needs an explicit session id.

`)
}
