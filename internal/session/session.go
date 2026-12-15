// Package session connects a PTY-backed process to the headless terminal core.
package session

import (
	"errors"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kiltum/term/internal/pty"
	"github.com/kiltum/term/internal/version"
	"github.com/kiltum/term/vt"
)

// The PTY writer is a single goroutine consuming a bounded queue. Input and
// terminal responses are enqueued without ever blocking the caller (the Gio
// frame goroutine and the session reader). When the queue is full, writes are
// dropped and the caller gets ErrWriteQueueFull; the reader never stalls on a
// reply, so draining output cannot deadlock against a child that is not
// reading its input.
const (
	writeQueueSize    = 256
	maxWriteQueueSize = 4 << 20
	maxWriteChunk     = 1 << 20
	// exitDrainTimeout bounds how long Done waits for the reader after the
	// child exits, so a descendant that still holds the PTY slave open cannot
	// keep the session (and its window) alive.
	exitDrainTimeout = 250 * time.Millisecond
)

// Default cell metrics used until the UI reports the real font size. They keep
// early pixel reports (XTWINOPS 14/16, image sizing) from answering zero.
const (
	defaultCellW = 8
	defaultCellH = 16
)

var (
	// ErrWriteQueueFull is returned when the bounded PTY write queue is full.
	// The write was dropped. This is a backpressure signal, not a fatal error.
	ErrWriteQueueFull = errors.New("session: write queue full")
	// ErrClosed is returned for writes after Close.
	ErrClosed = errors.New("session: closed")
	// MaxWriteFrameSize is the largest single Write accepted atomically.
	MaxWriteFrameSize = maxWriteQueueSize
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
	dir    string

	// mu guards screen and the pixel size reported to the child.
	mu sync.Mutex
	// pixelW and pixelH are the last reported TIOCGWINSZ pixel dimensions.
	pixelW, pixelH int

	// writeCh is the serialized PTY write queue. writePending bounds its bytes.
	// Only writeLoop touches the PTY, so input and replies never interleave.
	// writeMu makes multi-chunk frames atomic against other producers.
	writeMu      sync.Mutex
	writeCh      chan []byte
	writerStop   chan struct{}
	writerDone   chan struct{}
	writePending atomic.Int64

	damage     chan struct{}
	done       chan struct{}
	readerDone chan struct{}
	closing    chan struct{}

	closeOnce sync.Once
	doneOnce  sync.Once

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
		proc:       proc,
		screen:     vt.New(cfg.Cols, cfg.Rows),
		dir:        cfg.Dir,
		writeCh:    make(chan []byte, writeQueueSize),
		writerStop: make(chan struct{}),
		writerDone: make(chan struct{}),
		damage:     make(chan struct{}, 1),
		done:       make(chan struct{}),
		readerDone: make(chan struct{}),
		closing:    make(chan struct{}),
	}
	if cfg.Scrollback > 0 {
		s.screen.SetScrollback(cfg.Scrollback)
	}
	// Seed plausible cell metrics before any output is read. The UI replaces
	// them on its first frame, but an application that queries CSI 14/16 t or
	// sizes images before then must not see zeros.
	s.screen.SetCellSize(defaultCellW, defaultCellH)
	s.pixelW, s.pixelH = cfg.Cols*defaultCellW, cfg.Rows*defaultCellH
	if err := s.proc.ResizePixels(cfg.Cols, cfg.Rows, s.pixelW, s.pixelH); err != nil {
		slog.Debug("session: initial pixel size", "err", err)
	}
	if cfg.Init != nil {
		if err := cfg.Init(s.screen); err != nil {
			_ = s.proc.PTY.Close()
			_ = s.proc.KillGroup()
			_ = s.proc.Cmd.Wait()
			return nil, err
		}
	}
	go s.writeLoop()
	go s.waitLoop()
	go s.readLoop()
	return s, nil
}

// Write enqueues one frame of input for the child. It never blocks on the
// PTY: when the bounded queue cannot hold the whole frame, nothing is enqueued
// and ErrWriteQueueFull is returned. A frame larger than MaxWriteFrameSize is
// rejected as a whole.
func (s *Session) Write(p []byte) error {
	if len(p) == 0 {
		return nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	select {
	case <-s.writerStop:
		return ErrClosed
	default:
	}
	if len(p) > maxWriteQueueSize {
		return ErrWriteQueueFull
	}
	chunks := (len(p) + maxWriteChunk - 1) / maxWriteChunk
	if len(s.writeCh)+chunks > cap(s.writeCh) {
		return ErrWriteQueueFull
	}
	n := int64(len(p))
	if s.writePending.Add(n) > maxWriteQueueSize {
		s.writePending.Add(-n)
		return ErrWriteQueueFull
	}
	for len(p) > 0 {
		take := min(len(p), maxWriteChunk)
		buf := append([]byte(nil), p[:take]...)
		// Space was reserved under writeMu and only writeLoop drains it.
		s.writeCh <- buf
		p = p[take:]
	}
	return nil
}

// enqueue adds an already-owned byte slice to the writer queue without
// blocking. Replies from the read loop use it too, which keeps the reader from
// deadlocking when the child stops consuming input.
func (s *Session) enqueue(p []byte) error {
	if len(p) == 0 {
		return nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	select {
	case <-s.writerStop:
		return ErrClosed
	default:
	}
	n := int64(len(p))
	if s.writePending.Add(n) > maxWriteQueueSize {
		s.writePending.Add(-n)
		return ErrWriteQueueFull
	}
	select {
	case s.writeCh <- p:
		return nil
	default:
		s.writePending.Add(-n)
		return ErrWriteQueueFull
	}
}

// writeLoop is the only goroutine that writes to the PTY, serializing user
// input and terminal query responses. It exits when Close signals it.
func (s *Session) writeLoop() {
	defer close(s.writerDone)
	for {
		select {
		case <-s.writerStop:
			return
		case p := <-s.writeCh:
			_, err := s.proc.PTY.Write(p)
			s.writePending.Add(-int64(len(p)))
			if err != nil {
				// A PTY write error means the child side is gone. Keep draining
				// the queue so producers do not accumulate backpressure.
				slog.Debug("session: pty write", "err", err)
			}
		}
	}
}

// WithScreen calls fn with the screen under the session lock. fn must not
// perform blocking I/O.
func (s *Session) WithScreen(fn func(*vt.Screen)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s.screen)
}

// Dir returns the directory the session was started in.
func (s *Session) Dir() string { return s.dir }

// PID returns the child process id, or 0 before the child exists.
func (s *Session) PID() int {
	if s.proc == nil || s.proc.Cmd == nil || s.proc.Cmd.Process == nil {
		return 0
	}
	return s.proc.Cmd.Process.Pid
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

// Close terminates the child and its process group and waits for the reader
// and writer to finish.
func (s *Session) Close() {
	s.closeOnce.Do(func() {
		close(s.closing)
		close(s.writerStop)
		// Closing the PTY unblocks a writer parked in Write and the reader
		// parked in Read; killing the group also takes down descendants that
		// inherited the slave.
		_ = s.proc.PTY.Close()
		_ = s.proc.KillGroup()
	})
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
	}
	select {
	case <-s.writerDone:
	case <-time.After(time.Second):
	}
}

func (s *Session) readLoop() {
	defer close(s.readerDone)
	buf := make([]byte, 32<<10)
	for {
		n, err := s.proc.PTY.Read(buf)
		if n > 0 {
			s.mu.Lock()
			reply := append([]byte(nil), s.screen.Write(buf[:n])...)
			s.mu.Unlock()
			if len(reply) > 0 {
				// Never block the reader on a reply: a child that is not
				// reading its input would otherwise deadlock the session.
				if qerr := s.enqueue(reply); qerr != nil {
					slog.Debug("session: reply dropped", "err", qerr)
				}
			}
			s.notify()
		}
		if err != nil {
			return
		}
	}
}

// waitLoop reaps the child independently of the reader. Done is therefore
// closed on child exit even when the reader is stuck (for example, a descendant
// still holding the PTY slave on platforms that do not revoke it).
func (s *Session) waitLoop() {
	err := s.proc.Cmd.Wait()
	s.errMu.Lock()
	s.err = err
	s.errMu.Unlock()

	// Give the reader a brief chance to drain the final output. Close skips the
	// grace period because it has already torn the PTY down.
	waitForDrain(s.readerDone, s.closing, exitDrainTimeout)

	s.doneOnce.Do(func() { close(s.done) })
	s.notify()
}

// waitForDrain waits for the reader to finish after the child exits, but never
// longer than timeout. closing returns immediately because Close has already
// closed the PTY and killed the process group.
func waitForDrain(readerDone, closing <-chan struct{}, timeout time.Duration) {
	select {
	case <-readerDone:
	case <-closing:
	case <-time.After(timeout):
	}
}

func (s *Session) notify() {
	select {
	case s.damage <- struct{}{}:
	default:
	}
}

// mergeEnv returns env with duplicates removed and the terminal-related
// variables normalized. The last entry per key wins, so explicit overrides
// (ctl -env, MCP env) replace inherited values instead of being shadowed by
// the first match in the child's libc. A nil env means the current process
// environment.
func mergeEnv(env []string) []string {
	if len(env) == 0 {
		env = os.Environ()
	}
	skip := map[string]bool{
		"TERM":                 true,
		"COLORTERM":            true,
		"TERM_PROGRAM":         true,
		"TERM_PROGRAM_VERSION": true,
		"FORCE_HYPERLINK":      true,
	}
	last := make(map[string]int, len(env))
	for i, kv := range env {
		if k, _, ok := strings.Cut(kv, "="); ok {
			last[k] = i
		}
	}
	out := make([]string, 0, len(env)+5)
	for i, kv := range env {
		k, _, ok := strings.Cut(kv, "=")
		if !ok || last[k] != i || skip[k] {
			continue
		}
		out = append(out, kv)
	}
	out = append(out,
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
		"TERM_PROGRAM=term",
		"TERM_PROGRAM_VERSION="+version.Terminal(),
		// Tools often gate OSC 8 on a known terminal; this is the standard
		// capability override and the core understands the sequences.
		"FORCE_HYPERLINK=1",
	)
	return out
}
