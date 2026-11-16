package session

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kiltum/term/internal/version"
	"github.com/kiltum/term/vt"
)

func screenText(s *Session) string {
	var b strings.Builder
	s.WithScreen(func(sc *vt.Screen) {
		cols, rows := sc.Size()
		for y := 0; y < rows; y++ {
			b.WriteString(sc.TextRange(y, 0, cols))
			b.WriteByte('\n')
		}
	})
	return b.String()
}

func waitText(t *testing.T, s *Session, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(screenText(s), want) {
			return
		}
		select {
		case <-s.Done():
			if strings.Contains(screenText(s), want) {
				return
			}
			t.Fatalf("session exited before %q appeared; screen:\n%s", want, screenText(s))
		case <-time.After(10 * time.Millisecond):
		}
	}
	t.Fatalf("timeout waiting for %q; screen:\n%s", want, screenText(s))
}

func TestSessionRunsCommand(t *testing.T) {
	s, err := Start(Config{
		Name: "/bin/sh",
		Args: []string{"-c", "printf hello"},
		Cols: 40,
		Rows: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	waitText(t, s, "hello")
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("session did not finish")
	}
	if err := s.Err(); err != nil {
		t.Fatalf("exit error: %v", err)
	}
}

func TestSessionResize(t *testing.T) {
	s, err := Start(Config{
		Name: "/bin/sh",
		Args: []string{"-c", `stty size; while IFS= read -r line; do stty size; done`},
		Cols: 80,
		Rows: 24,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	waitText(t, s, "24 80")
	if err := s.Resize(100, 30); err != nil {
		t.Fatal(err)
	}
	if err := s.Write([]byte("\n")); err != nil {
		t.Fatal(err)
	}
	waitText(t, s, "30 100")
}

func TestSessionWritesQueryReplies(t *testing.T) {
	script := `/usr/bin/printf '\033[6n'; IFS= read -r -n 6 r; /usr/bin/printf 'HEX:'; /usr/bin/printf '%s' "$r" | od -An -tx1 | tr -d ' \n'`
	s, err := Start(Config{
		Name: "/bin/bash",
		Args: []string{"-c", script},
		Cols: 40,
		Rows: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	waitText(t, s, "HEX:1b5b313b3152")
}

func TestSessionCloseTerminates(t *testing.T) {
	s, err := Start(Config{
		Name: "/bin/sh",
		Args: []string{"-c", "sleep 30"},
		Cols: 40,
		Rows: 10,
	})
	if err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	s.Close()
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("Close took %s", d)
	}
	select {
	case <-s.Done():
	default:
		t.Fatal("Done not closed after Close")
	}
}

func TestStartMissingCommand(t *testing.T) {
	if _, err := Start(Config{Name: "/nonexistent/term-test-command"}); err == nil {
		t.Fatal("expected an error")
	}
}

func TestMergeEnv(t *testing.T) {
	env := mergeEnv([]string{"PATH=/bin", "TERM=dumb", "TERM_PROGRAM_VERSION=0.1.0", "FORCE_HYPERLINK=0", "FOO=bar"})
	joined := strings.Join(env, "\n")
	for _, want := range []string{
		"PATH=/bin", "FOO=bar", "TERM=xterm-256color", "COLORTERM=truecolor",
		"TERM_PROGRAM=term", "TERM_PROGRAM_VERSION=" + version.Terminal(), "FORCE_HYPERLINK=1",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("env missing %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "TERM=dumb") {
		t.Errorf("old TERM was not replaced:\n%s", joined)
	}
	if strings.Contains(joined, "FORCE_HYPERLINK=0") {
		t.Errorf("old FORCE_HYPERLINK was not replaced:\n%s", joined)
	}
	if strings.Contains(joined, "TERM_PROGRAM_VERSION=0.1.0") {
		t.Errorf("old TERM_PROGRAM_VERSION was not replaced:\n%s", joined)
	}
}

func TestSessionInitRunsBeforeOutput(t *testing.T) {
	fg := vt.RGBColor(1, 2, 3)
	bg := vt.RGBColor(4, 5, 6)
	s, err := Start(Config{
		Name: "/bin/sh",
		Args: []string{"-c", "printf hi"},
		Init: func(sc *vt.Screen) error {
			sc.SetDefaultColors(fg, bg, fg)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	var gotFG, gotBG vt.Color
	s.WithScreen(func(sc *vt.Screen) {
		gotFG, gotBG, _ = sc.DefaultColors()
	})
	if gotFG != fg || gotBG != bg {
		t.Fatalf("colors = %+v %+v", gotFG, gotBG)
	}
	waitText(t, s, "hi")
}

// TestSessionInitialCellMetrics proves the fallback cell size is installed
// before output is read, so an application that queries CSI 16 t early gets a
// real pixel size instead of zeros.
func TestSessionInitialCellMetrics(t *testing.T) {
	script := `/usr/bin/printf '\033[16t'; IFS= read -r -n 9 r; /usr/bin/printf 'HEX:'; /usr/bin/printf '%s' "$r" | od -An -tx1 | tr -d ' \n'`
	s, err := Start(Config{
		Name: "/bin/bash",
		Args: []string{"-c", script},
		Cols: 40,
		Rows: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// 8x16 fallback cells: CSI 6;16;8 t.
	waitText(t, s, "HEX:1b5b363b31363b3874")
}

// TestSessionExitStatus reports the child's exit status through Err.
func TestSessionExitStatus(t *testing.T) {
	s, err := Start(Config{Name: "/bin/sh", Args: []string{"-c", "exit 3"}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("session did not finish")
	}
	var exitErr *exec.ExitError
	if !errors.As(s.Err(), &exitErr) {
		t.Fatalf("Err = %v, want *exec.ExitError", s.Err())
	}
	if got := exitErr.ExitCode(); got != 3 {
		t.Fatalf("exit code = %d, want 3", got)
	}
}

// TestSessionDoneWithDescendant covers a child that exits while a descendant
// holds the PTY slave. Cmd.Wait runs on its own goroutine, so Done closes even
// if the reader never reaches EOF. (macOS revokes the terminal when the session
// leader exits, so the reader may also see EOF here; waitForDrain covers the
// stuck-reader branch directly.)
func TestSessionDoneWithDescendant(t *testing.T) {
	s, err := Start(Config{
		Name: "/bin/sh",
		// A background job's stdin is /dev/null, so duplicate the PTY slave into
		// fd 3 first and hand that to the sleeping child. nohup keeps it alive
		// across the session leader's SIGHUP where the platform allows it.
		Args: []string{"-c", "exec 3<&0; nohup /bin/sh -c 'sleep 30' <&3 >/dev/null 2>&1 & exit 0"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	select {
	case <-s.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("Done did not close after the child exited")
	}
	if err := s.Err(); err != nil {
		t.Fatalf("Err = %v, want a clean exit", err)
	}
}

// TestWaitForDrain pins the exit grace policy: wait for the reader, but never
// past the timeout, and skip the wait entirely when Close is tearing down.
func TestWaitForDrain(t *testing.T) {
	closedReader := make(chan struct{})
	close(closedReader)
	open := make(chan struct{})

	start := time.Now()
	waitForDrain(closedReader, open, time.Hour)
	if d := time.Since(start); d > time.Second {
		t.Fatalf("drained reader waited %s", d)
	}

	start = time.Now()
	waitForDrain(make(chan struct{}), open, 30*time.Millisecond)
	if d := time.Since(start); d < 20*time.Millisecond || d > time.Second {
		t.Fatalf("stuck reader waited %s, want about the timeout", d)
	}

	closing := make(chan struct{})
	close(closing)
	start = time.Now()
	waitForDrain(make(chan struct{}), closing, time.Hour)
	if d := time.Since(start); d > time.Second {
		t.Fatalf("closing session waited %s", d)
	}
}

// TestSessionWriteBackpressure proves writes never block the caller when the
// child stops reading: the bounded queue fills and returns ErrWriteQueueFull,
// and Close still tears the session down promptly with a writer parked in the
// PTY write.
func TestSessionWriteBackpressure(t *testing.T) {
	s, err := Start(Config{Name: "/bin/sh", Args: []string{"-c", "sleep 30"}})
	if err != nil {
		t.Fatal(err)
	}

	chunk := make([]byte, 4096)
	deadline := time.Now().Add(5 * time.Second)
	full := false
	for time.Now().Before(deadline) {
		if err := s.Write(chunk); errors.Is(err, ErrWriteQueueFull) {
			full = true
			break
		}
	}
	if !full {
		t.Fatal("write queue never reported full; Write likely blocked")
	}

	start := time.Now()
	s.Close()
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("Close with blocked writer took %s", d)
	}
	select {
	case <-s.Done():
	default:
		t.Fatal("Done not closed after Close")
	}
}

// TestSessionWriteAfterClose checks the closed-session error path.
func TestSessionWriteAfterClose(t *testing.T) {
	s, err := Start(Config{Name: "/bin/sh", Args: []string{"-c", "cat"}})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if err := s.Write([]byte("x")); !errors.Is(err, ErrClosed) {
		t.Fatalf("Write after Close = %v, want ErrClosed", err)
	}
}
