// Package pty starts a child process attached to a pseudo-terminal.
package pty

import (
	"fmt"

	gopty "github.com/aymanbagabas/go-pty"
)

// Config describes a process to start on a PTY.
type Config struct {
	Name string
	Args []string
	Env  []string
	Dir  string

	Cols int
	Rows int
}

// Process is a running child attached to a pseudo-terminal.
type Process struct {
	PTY gopty.Pty
	Cmd *gopty.Cmd
}

// Start spawns cfg.Name with its stdio attached to a new PTY and sets the
// initial window size.
func Start(cfg Config) (*Process, error) {
	if cfg.Name == "" {
		return nil, fmt.Errorf("pty: empty command")
	}
	if cfg.Cols < 1 {
		cfg.Cols = 80
	}
	if cfg.Rows < 1 {
		cfg.Rows = 24
	}

	t, err := gopty.New()
	if err != nil {
		return nil, fmt.Errorf("pty: create: %w", err)
	}

	cmd := t.Command(cfg.Name, cfg.Args...)
	cmd.Env = cfg.Env
	cmd.Dir = cfg.Dir
	if err := cmd.Start(); err != nil {
		_ = t.Close()
		return nil, fmt.Errorf("pty: start %s: %w", cfg.Name, err)
	}
	if err := t.Resize(cfg.Cols, cfg.Rows); err != nil {
		_ = t.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
		return nil, fmt.Errorf("pty: resize: %w", err)
	}

	return &Process{PTY: t, Cmd: cmd}, nil
}

// Resize updates the PTY window size, which delivers SIGWINCH to the child.
func (p *Process) Resize(cols, rows int) error {
	if cols < 1 || rows < 1 {
		return nil
	}
	return p.PTY.Resize(cols, rows)
}
