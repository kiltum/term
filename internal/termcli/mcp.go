package termcli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/kiltum/term/internal/launch"
	"github.com/kiltum/term/internal/mcp"
)

// MCP serves the terminal core to an MCP client over stdio. Standard output
// carries JSON-RPC only; diagnostics go to stderr.
func MCP(args []string) error {
	if len(args) == 1 {
		switch args[0] {
		case "help":
			// The detailed guide is written for an LLM/automation agent.
			MCPAgentGuide(os.Stdout)
			return nil
		case "-h", "--help":
			MCPUsage(os.Stdout)
			return nil
		}
	}
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	// stdout carries JSON-RPC; flag errors and usage must go to stderr.
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "", "core config when a new core is started")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q (run \"term help mcp\")", fs.Arg(0))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ensure := func() (string, error) {
		path, err := launch.EnsureCore(*configPath)
		if err != nil {
			return "", err
		}
		return path, nil
	}
	err := mcp.New(ensure).Run(ctx)
	if err != nil && !errors.Is(err, context.Canceled) {
		slog.Debug("term mcp", "err", err)
		return err
	}
	return nil
}
