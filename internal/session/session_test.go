package session

import (
	"strings"
	"testing"
	"time"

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
	env := mergeEnv([]string{"PATH=/bin", "TERM=dumb", "FOO=bar"})
	joined := strings.Join(env, "\n")
	for _, want := range []string{"PATH=/bin", "FOO=bar", "TERM=xterm-256color", "COLORTERM=truecolor", "TERM_PROGRAM=term"} {
		if !strings.Contains(joined, want) {
			t.Errorf("env missing %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "TERM=dumb") {
		t.Errorf("old TERM was not replaced:\n%s", joined)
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
