// Package remote connects a local UI client to a core on another machine over
// SSH. It spawns the user's ssh binary in batch mode and tunnels TERM-IPC/1
// through the remote term __remote-proxy command's stdio. SSH owns
// authentication, encryption and host-key verification; the core keeps its
// same-user Unix socket and no network listener is added.
package remote

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/policy"
	"github.com/kiltum/term/internal/protocol"
)

// Magic is emitted by term __remote-proxy before any TERM-IPC bytes. The local
// side scans past remote shell startup output until it sees this marker.
const Magic = "TERM-REMOTE/1\n"

const (
	preambleTimeout = 20 * time.Second
	preambleLimit   = 4 << 20
)

// Target describes one remote machine.
type Target struct {
	// Host is passed to ssh as the destination, e.g. user@host or an alias.
	Host string
	// Port is the ssh -p value; zero uses the user's ssh config.
	Port int
	// Term is the remote launcher path or name. Empty uses "term".
	Term string
	// Config is an optional remote config path passed to __remote-proxy.
	Config string
	// SSHArgs are extra arguments appended before the destination.
	SSHArgs []string
	// Env entries are set for the remote command only ("KEY=VALUE").
	Env []string
}

// Connect starts ssh, waits for the proxy marker and returns a client
// connection speaking TERM-IPC/1 to the remote core.
func Connect(ctx context.Context, target Target, hello protocol.Hello) (*client.Conn, error) {
	stream, err := Open(ctx, target)
	if err != nil {
		return nil, err
	}
	conn, err := client.NewStream(stream, hello)
	if err != nil {
		_ = stream.Close()
		return nil, err
	}
	return conn, nil
}

// mayPrompt reports whether ssh may ask the user for a password, one-time
// code or host-key confirmation. A child ssh inherits our controlling
// terminal, and ssh writes its prompts to /dev/tty directly, so the protocol
// stream on stdout stays clean. Without a terminal, BatchMode fails fast
// instead of hanging on a prompt nobody can answer.
var mayPrompt = hasControllingTTY

func hasControllingTTY() bool {
	f, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

// sshLevelFailure reports ssh exiting with its own error status (255), as
// opposed to the remote command's exit status (e.g. 127 for a missing
// binary). ssh documents 255 as its failure status; the remote command's
// status is passed through otherwise.
func sshLevelFailure(err error) bool {
	var ee *exec.ExitError
	return errors.As(err, &ee) && ee.ExitCode() == 255
}

// connectionArgs builds the ssh arguments that do not depend on the remote
// command. prompts controls BatchMode.
func connectionArgs(target Target, prompts bool) []string {
	args := []string{"-T", "-o", "ConnectTimeout=10"}
	if !prompts {
		args = append(args, "-o", "BatchMode=yes")
	}
	if target.Port > 0 {
		args = append(args, "-p", strconv.Itoa(target.Port))
	}
	return append(args, target.SSHArgs...)
}

// Open starts ssh and returns the raw tunnel stream after the marker. Callers
// usually use Connect instead.
func Open(ctx context.Context, target Target) (io.ReadWriteCloser, error) {
	if target.Host == "" {
		return nil, errors.New("remote: empty ssh host")
	}
	if strings.HasPrefix(target.Host, "-") {
		return nil, fmt.Errorf("remote: invalid ssh host %q: put ssh flags (like -J) before --ssh, or use --ssh=host", target.Host)
	}
	term := target.Term
	if term == "" {
		term = "term-headless"
	}
	remoteCmd := shellJoin(term, "__remote-proxy")
	if target.Config != "" {
		remoteCmd += " -config " + shellQuote(target.Config)
	}
	if len(target.Env) > 0 {
		env := []string{"env"}
		env = append(env, target.Env...)
		env = append(env, term, "__remote-proxy")
		if target.Config != "" {
			env = append(env, "-config", target.Config)
		}
		remoteCmd = shellJoin(env...)
	}
	prompts := mayPrompt()
	args := connectionArgs(target, prompts)
	args = append(args, target.Host, remoteCmd)

	cmd := exec.CommandContext(ctx, "ssh", args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("remote: ssh stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("remote: ssh stdout: %w", err)
	}
	var stderr tailBuffer
	cmd.Stderr = &stderr
	// The child environment is left exactly as inherited. ssh may forward
	// LC_*/LANG to the remote session (SendEnv/AcceptEnv is common), so
	// changing it here would rewrite the remote shell's locale.
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("remote: start ssh: %w", err)
	}
	reader := bufio.NewReader(stdout)
	// Kill a silent ssh after the preamble deadline. waitPreamble also checks a
	// deadline between reads, but a read that never returns would otherwise
	// block forever.
	preambleTimer := time.AfterFunc(preambleTimeout, func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	})
	defer preambleTimer.Stop()
	if err := waitPreamble(reader, preambleTimeout); err != nil {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		waitErr := cmd.Wait()
		detail := strings.TrimSpace(policy.SanitizeText(stderr.String(), 512))
		// ssh exits 255 for its own failures (auth, connection, host key) and
		// with the remote command's status otherwise (127 for a missing
		// binary). The exit status is locale-independent: no need to match
		// translated stderr text or touch the environment.
		if !prompts && sshLevelFailure(waitErr) {
			const hint = "ssh had no terminal for prompts; use a key or ssh-agent, or run from a terminal"
			if detail != "" {
				detail += " (" + hint + ")"
			} else {
				detail = hint
			}
		}
		if detail != "" {
			return nil, fmt.Errorf("remote: %w: %s", err, detail)
		}
		return nil, fmt.Errorf("remote: %w", err)
	}
	return &stream{r: reader, w: stdin, stdout: stdout, cmd: cmd, stderr: &stderr}, nil
}

// waitPreamble discards remote shell startup noise until Magic appears.
func waitPreamble(r *bufio.Reader, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	window := make([]byte, 0, len(Magic))
	buf := make([]byte, 1)
	read := 0
	for read < preambleLimit {
		if time.Now().After(deadline) {
			return errors.New("timed out waiting for the remote proxy")
		}
		n, err := r.Read(buf)
		if n > 0 {
			read++
			window = append(window, buf[0])
			if len(window) > len(Magic) {
				window = window[1:]
			}
			if string(window) == Magic {
				return nil
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return errors.New("ssh closed before the remote proxy started")
			}
			return err
		}
	}
	return errors.New("remote proxy marker not found")
}

// stream is an ssh child's stdio paired with its process lifetime.
type stream struct {
	r      *bufio.Reader
	w      io.WriteCloser
	stdout io.ReadCloser
	cmd    *exec.Cmd
	stderr *tailBuffer

	once sync.Once
}

const (
	writeTimeout = 5 * time.Second
	// writeChunk bounds one pipe write so a large frame makes progress on a
	// slow link. Each chunk gets its own stall timer; a truly wedged chunk
	// still kills the tunnel.
	writeChunk = 32 << 10
)

func (s *stream) Read(p []byte) (int, error) { return s.r.Read(p) }

// SetDeadline applies a read deadline to ssh stdout and a write deadline to
// ssh stdin, so a control client's bounded attach cannot hang on a wedged
// remote core. Both pipes are os.Files, which support deadlines.
func (s *stream) SetDeadline(t time.Time) error {
	var errs []error
	if d, ok := s.stdout.(interface{ SetReadDeadline(time.Time) error }); ok {
		errs = append(errs, d.SetReadDeadline(t))
	}
	if d, ok := s.w.(interface{ SetWriteDeadline(time.Time) error }); ok {
		errs = append(errs, d.SetWriteDeadline(t))
	}
	return errors.Join(errs...)
}

// Write bounds each stalled chunk so a dead or very slow link cannot block the
// UI event loop forever. Losing a chunk closes the tunnel; sessions stay alive
// in the remote core and can be reattached.
func (s *stream) Write(p []byte) (int, error) {
	written := 0
	for len(p) > 0 {
		n := len(p)
		if n > writeChunk {
			n = writeChunk
		}
		timer := time.AfterFunc(writeTimeout, func() {
			_ = s.w.Close()
			if s.cmd != nil && s.cmd.Process != nil {
				_ = s.cmd.Process.Kill()
			}
		})
		got, err := s.w.Write(p[:n])
		timer.Stop()
		written += got
		p = p[n:]
		if err != nil {
			return written, err
		}
		if got != n {
			return written, io.ErrShortWrite
		}
	}
	return written, nil
}

// Close ends the ssh child and reaps it. The remote core and its sessions are
// not affected.
func (s *stream) Close() error {
	s.once.Do(func() {
		if s.w != nil {
			_ = s.w.Close()
		}
		if s.cmd != nil && s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
			done := make(chan struct{})
			go func() {
				_ = s.cmd.Wait()
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
			}
		}
	})
	return nil
}

// tailBuffer keeps the last few KiB of ssh stderr for error reporting.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

const tailLimit = 8 << 10

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if len(b.buf) > tailLimit {
		b.buf = b.buf[len(b.buf)-tailLimit:]
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

// shellQuote quotes one token for the remote POSIX shell.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func shellJoin(args ...string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = shellQuote(arg)
	}
	return strings.Join(quoted, " ")
}
