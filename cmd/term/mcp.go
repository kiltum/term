package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/kiltum/term/internal/launch"
	"github.com/kiltum/term/internal/mcp"
)

// runMCP serves the terminal core to an MCP client over stdio. Standard output
// carries JSON-RPC only; diagnostics go to stderr.
func runMCP(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	configPath := fs.String("config", "", "core config when a new core is started")
	if err := fs.Parse(args); err != nil {
		return err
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
