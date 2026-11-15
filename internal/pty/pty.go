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

// KillGroup terminates the child process group so descendants that inherited
// the PTY slave do not survive the session. It falls back to killing the
// direct child when the process group cannot be signalled.
func (p *Process) KillGroup() error {
	return killGroup(p.Cmd.Process)
}

// Resize updates the PTY window size, which delivers SIGWINCH to the child.
func (p *Process) Resize(cols, rows int) error {
	return p.ResizePixels(cols, rows, 0, 0)
}

// ResizePixels updates the PTY window size including the pixel dimensions
// reported by TIOCGWINSZ. Programs such as kitty's icat use the pixel fields to
// size images; zero means the terminal did not report them.
func (p *Process) ResizePixels(cols, rows, pixelW, pixelH int) error {
	if cols < 1 || rows < 1 {
		return nil
	}
	if unixPTY, ok := p.PTY.(gopty.UnixPty); ok {
		return unixPTY.SetWinsize(&gopty.Winsize{
			Row:    clampWinsize(rows),
			Col:    clampWinsize(cols),
			Xpixel: clampWinsize(pixelW),
			Ypixel: clampWinsize(pixelH),
		})
	}
	return p.PTY.Resize(cols, rows)
}

func clampWinsize(v int) uint16 {
	if v < 0 {
		return 0
	}
	if v > 65535 {
		return 65535
	}
	return uint16(v)
}
