// Package session connects a PTY-backed process to the headless terminal core.
package session

import (
	"os"
	"strings"
	"sync"
	"time"

	"github.com/kiltum/term/internal/pty"
	"github.com/kiltum/term/vt"
)

// Config describes a terminal session.
type Config struct {
	Name string
	Args []string
	Env  []string
	Dir  string

	Cols int
	Rows int

	// Scrollback overrides the default scrollback limit when positive.
	Scrollback int

	// Init, when non-nil, runs before output is read. It is the place to apply
	// themes and screen options without racing the parser.
	Init func(*vt.Screen) error
}

// Session owns a PTY process and the terminal screen it feeds.
type Session struct {
	proc   *pty.Process
	screen *vt.Screen

	// mu guards screen and the pixel size reported to the child.
	mu sync.Mutex
	// pixelW and pixelH are the last reported TIOCGWINSZ pixel dimensions.
	pixelW, pixelH int
	// writeMu serializes writes to the PTY (user input and query replies).
	writeMu sync.Mutex

	damage chan struct{}
	done   chan struct{}

	closeOnce sync.Once
	doneOnce  sync.Once
	waitOnce  sync.Once
	waitErr   error

	errMu sync.Mutex
	err   error
}

// Start spawns the configured command and begins reading its output.
func Start(cfg Config) (*Session, error) {
	if cfg.Cols < 1 {
		cfg.Cols = 80
	}
	if cfg.Rows < 1 {
		cfg.Rows = 24
	}
	cfg.Env = mergeEnv(cfg.Env)

	proc, err := pty.Start(pty.Config{
		Name: cfg.Name,
		Args: cfg.Args,
		Env:  cfg.Env,
		Dir:  cfg.Dir,
		Cols: cfg.Cols,
		Rows: cfg.Rows,
	})
	if err != nil {
		return nil, err
	}

	s := &Session{
		proc:   proc,
		screen: vt.New(cfg.Cols, cfg.Rows),
		damage: make(chan struct{}, 1),
		done:   make(chan struct{}),
	}
	if cfg.Scrollback > 0 {
		s.screen.SetScrollback(cfg.Scrollback)
	}
	if cfg.Init != nil {
		if err := cfg.Init(s.screen); err != nil {
			_ = s.proc.PTY.Close()
			if s.proc.Cmd.Process != nil {
				_ = s.proc.Cmd.Process.Kill()
			}
			_ = s.proc.Cmd.Wait()
			return nil, err
		}
	}
	go s.readLoop()
	return s, nil
}

// Write sends input to the child.
func (s *Session) Write(p []byte) error {
	if len(p) == 0 {
		return nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.proc.PTY.Write(p)
	return err
}

// WithScreen calls fn with the screen under the session lock. fn must not
// perform blocking I/O.
func (s *Session) WithScreen(fn func(*vt.Screen)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s.screen)
}

// Size returns the current screen dimensions.
func (s *Session) Size() (cols, rows int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.screen.Size()
}

// Modes returns a snapshot of the terminal modes.
func (s *Session) Modes() vt.Modes {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.screen.Modes()
}

// ScrollbackLen returns the number of retained scrollback lines.
func (s *Session) ScrollbackLen() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.screen.ScrollbackLen()
}

// Resize updates both the screen model and the PTY.
func (s *Session) Resize(cols, rows int) error {
	return s.ResizePixels(cols, rows, 0, 0)
}

// ResizePixels resizes the screen and PTY and reports the pixel dimensions in
// the child's window size. Pixel values of zero leave an existing pixel size
// unspecified; the UI supplies them once it knows the cell metrics.
func (s *Session) ResizePixels(cols, rows, pixelW, pixelH int) error {
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}

	s.mu.Lock()
	curCols, curRows := s.screen.Size()
	prevW, prevH := s.pixelW, s.pixelH
	if pixelW > 0 || pixelH > 0 {
		s.pixelW, s.pixelH = pixelW, pixelH
	} else {
		pixelW, pixelH = s.pixelW, s.pixelH
	}
	sizeChanged := curCols != cols || curRows != rows
	pixelsChanged := s.pixelW != prevW || s.pixelH != prevH
	if sizeChanged {
		s.screen.Resize(cols, rows)
	}
	s.mu.Unlock()

	if !sizeChanged && !pixelsChanged {
		return nil
	}
	if err := s.proc.ResizePixels(cols, rows, pixelW, pixelH); err != nil {
		return err
	}
	s.notify()
	return nil
}

// Damage is signalled when the screen may have changed.
func (s *Session) Damage() <-chan struct{} { return s.damage }

// Done is closed when the child exits or the session is closed.
func (s *Session) Done() <-chan struct{} { return s.done }

// Err returns the child's exit error, if any, after Done is closed.
func (s *Session) Err() error {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	return s.err
}

// Close terminates the child and waits for the reader to finish.
func (s *Session) Close() {
	s.closeOnce.Do(func() {
		_ = s.proc.PTY.Close()
		if s.proc.Cmd.Process != nil {
			_ = s.proc.Cmd.Process.Kill()
		}
	})
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
	}
}

func (s *Session) readLoop() {
	buf := make([]byte, 32<<10)
	for {
		n, err := s.proc.PTY.Read(buf)
		if n > 0 {
			s.mu.Lock()
			reply := append([]byte(nil), s.screen.Write(buf[:n])...)
			s.mu.Unlock()
			if len(reply) > 0 {
				// Reply bytes are terminal responses to queries; send them back.
				_ = s.Write(reply)
			}
			s.notify()
		}
		if err != nil {
			s.wait()
			s.finish(s.waitErr)
			return
		}
	}
}

func (s *Session) wait() {
	s.waitOnce.Do(func() {
		s.waitErr = s.proc.Cmd.Wait()
	})
}

func (s *Session) finish(err error) {
	s.errMu.Lock()
	s.err = err
	s.errMu.Unlock()

	s.doneOnce.Do(func() { close(s.done) })
	s.notify()
}

func (s *Session) notify() {
	select {
	case s.damage <- struct{}{}:
	default:
	}
}

// mergeEnv returns env with the terminal-related variables normalized.
// A nil env means the current process environment.
func mergeEnv(env []string) []string {
	if len(env) == 0 {
		env = os.Environ()
	}
	skip := map[string]bool{
		"TERM":                 true,
		"COLORTERM":            true,
		"TERM_PROGRAM":         true,
		"TERM_PROGRAM_VERSION": true,
	}
	out := make([]string, 0, len(env)+4)
	for _, kv := range env {
		if k, _, ok := strings.Cut(kv, "="); ok && skip[k] {
			continue
		}
		out = append(out, kv)
	}
	out = append(out,
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
		"TERM_PROGRAM=term",
		"TERM_PROGRAM_VERSION=0.1.0",
	)
	return out
}
