package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/termcli"
)

// The headless CLI lives in internal/termcli so term and term-headless share
// one implementation. These wrappers keep the GUI command's usage text and
// error prefixes local.
func runCtl(args []string) error                          { return termcli.Ctl(args) }
func runList(args []string) error                         { return termcli.List(args) }
func runRename(args []string) error                       { return termcli.Rename(args) }
func runMCP(args []string) error                          { return termcli.MCP(args) }
func parseSessionID(s string) (protocol.SessionID, error) { return termcli.ParseSessionID(s) }
func ctlUsage(w io.Writer)                                { termcli.CtlUsage(w) }
func mcpUsage(w io.Writer)                                { termcli.MCPUsage(w) }
func renameUsage(w io.Writer)                             { termcli.RenameUsage(w) }

// envFlags collects a repeatable KEY=VALUE flag for --ssh-env.
type envFlags []string

func (e *envFlags) String() string { return strings.Join(*e, ",") }
func (e *envFlags) Set(v string) error {
	if !strings.Contains(v, "=") {
		return fmt.Errorf("env %q is not KEY=VALUE", v)
	}
	*e = append(*e, v)
	return nil
}
