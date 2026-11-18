package termcli

import (
	"fmt"
	"io"
)

// CtlUsage writes the shared `term ctl` / `term-headless ctl` help.
func CtlUsage(w io.Writer) {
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
  capture <session> <pane>       print visible text (-scrollback N, -raw, -json)
  wait <session> <pane>          wait for -match text or quiet output (-raw)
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

// MCPUsage writes the shared MCP server help.
func MCPUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, `Usage: term mcp

Serve the local core as a Model Context Protocol server over stdio. Standard
output carries JSON-RPC only; diagnostics go to stderr. The server starts a
core lazily when a tool creates the first session.

Tools: term_list_sessions, term_create_session, term_list_panes, term_send,
term_capture, term_wait, term_resize, term_close_session, term_rename_session,
term_observe_session, term_detach_session.

Client configuration example:
  {"mcpServers":{"term":{"command":"term","args":["mcp"]}}}

`)
}
