package main

import (
	"flag"
	"fmt"
	"io"
	"net"
	"os"

	"github.com/kiltum/term/internal/launch"
	"github.com/kiltum/term/internal/remote"
)

// runRemoteProxy is the remote half of `term attach --ssh`. It ensures the
// per-user core is running and tunnels its Unix socket over stdin/stdout.
// stderr is diagnostics; stdout carries the marker followed by TERM-IPC.
func runRemoteProxy(args []string) error {
	fs := flag.NewFlagSet("__remote-proxy", flag.ContinueOnError)
	configPath := fs.String("config", "", "core config file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	path, err := launch.EnsureCore(*configPath)
	if err != nil {
		return err
	}
	conn, err := net.Dial("unix", path)
	if err != nil {
		return fmt.Errorf("connect core: %w", err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := io.WriteString(os.Stdout, remote.Magic); err != nil {
		return err
	}
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(os.Stdout, conn)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(conn, os.Stdin)
		done <- struct{}{}
	}()
	<-done
	_ = conn.Close()
	_ = os.Stdin.Close()
	<-done
	return nil
}
