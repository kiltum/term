package main

import (
	"flag"
	"fmt"
	"io"
)

// mainUsage is the top-level help shown by `term --help`, `term help` and flag
// errors.
func mainUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, `term — GPU-accelerated terminal emulator

Usage:
  term                      start a terminal, or attach to one
  term [--ssh host] [id]    attach to a remote core over SSH
  term attach [--ssh host] [session-id]
                            attach a window to a live local or remote session
  term ls [--json]          list live sessions
  term ctl <command>        headless control CLI (see: term ctl help)
  term mcp                  stdio MCP server for local agents
  term icat [flags] <image>...  display images/GIFs inline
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

List live sessions with their id, tab/pane counts and whether a controller
(UI window or agent) is attached. Does not start a core.

`)
	case "attach":
		attachUsage(w)
	case "ctl":
		ctlUsage(w)
	case "mcp":
		mcpUsage(w)
	case "icat":
		_, _ = fmt.Fprint(w, `Usage: term icat [flags] <image>...

Display PNG/JPEG/GIF images inline through the kitty graphics protocol.
Run "term icat -h" for the flag list.

`)
	default:
		return false
	}
	return true
}

func attachUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, `Usage: term attach [session-id]

Open a UI window attached to a live session. With no id, attach to the newest
free session (or create one when every session is already attached). Use
"term ls" to see ids and attached/free status.

`)
}

func ctlUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, `Usage: term ctl <command> [flags] [arguments]

Headless control CLI over the local core. Objects are identified by the session
and pane ids printed by "term ctl new" (or "term ls"/"term ctl panes").
Sessions created by ctl keep running after the command exits.

Commands:
  ls [--json]                    list live sessions
  new [flags] [--] [argv...]     create a session; -shell runs a command string,
                                  -name/-cwd/-env/-cols/-rows set the session,
                                  a positional argv sets program and arguments
  panes [--json] <session>       list panes
  send <session> <pane> <text>... [--enter]  type text
  keys <session> <pane> <key>... send named keys (ctrl+c, escape, up, shift+tab)
  capture <session> <pane>       print visible text (-scrollback N, -json)
  wait <session> <pane>          wait for -match text or quiet output
  resize <session> <pane> <cols> <rows>
  close <session>                destructive: end the session and its panes

Flags may appear before or after positional arguments. Per-command flags are
shown by "term ctl <command> -h".

Examples:
  term ctl new --name build
  term ctl send 2 1 'make test' --enter
  term ctl wait 2 1 --match 'BUILD SUCCESS' --timeout 60s
  term ctl capture 2 1 --scrollback 200 --json
  term ctl close 2
`)
}

func mcpUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, `Usage: term mcp

Serve the local core as a Model Context Protocol server over stdio. Standard
output carries JSON-RPC only; diagnostics go to stderr. The server starts a
core lazily when a tool creates the first session.

Tools: term_list_sessions, term_create_session, term_list_panes, term_send,
term_capture, term_wait, term_resize, term_close_session,
term_observe_session, term_detach_session.

Client configuration example:
  {"mcpServers":{"term":{"command":"term","args":["mcp"]}}}

`)
}
