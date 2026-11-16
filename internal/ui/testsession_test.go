package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/kiltum/term/internal/session"
	"github.com/kiltum/term/vt"
)

// startSession spawns a real short-lived shell command for tests that need a
// *session.Session (the UI owns concrete sessions, not an interface). The
// session is closed when the test ends.
func startSession(t *testing.T, script string, cols, rows int) *session.Session {
	t.Helper()
	if cols <= 0 {
		cols = 40
	}
	if rows <= 0 {
		rows = 10
	}
	s, err := session.Start(session.Config{
		Name: "/bin/sh",
		Args: []string{"-c", script},
		Cols: cols,
		Rows: rows,
	})
	if err != nil {
		t.Fatalf("start session: %v", err)
	}
	t.Cleanup(s.Close)
	return s
}

// startExitedSession starts a command and waits for its child to exit, leaving
// a usable screen snapshot behind.
func startExitedSession(t *testing.T, script string) *session.Session {
	t.Helper()
	s := startSession(t, script, 40, 10)
	waitFor(t, "session exit", func() bool {
		select {
		case <-s.Done():
			return true
		default:
			return false
		}
	})
	return s
}

// waitFor polls fn until it is true. Tests use bounded polling instead of
// fixed sleeps so they stay fast and deterministic.
func waitFor(t *testing.T, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

// screenString returns the visible grid as text.
func screenString(s *session.Session) string {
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

// waitScreen waits until the visible grid contains want.
func waitScreen(t *testing.T, s *session.Session, want string) {
	t.Helper()
	waitFor(t, "screen text "+want, func() bool {
		return strings.Contains(screenString(s), want)
	})
}
