package main

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

// The TIS API only answers on the process main thread, and go test runs each
// test on its own goroutine. The helper path below runs from TestMain, which
// the testing framework calls on the main goroutine, so the real query path is
// exercised instead of only the "unsupported" branch.
func TestMain(m *testing.M) {
	if os.Getenv("TERM_INPUT_SOURCE_HELPER") == "1" {
		runtime.LockOSThread()
		if err := runInputSource(nil); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// TestInputSourceCommand pins the command against the host: it prints the
// layout where the platform has one and fails cleanly where it does not.
func TestInputSourceCommand(t *testing.T) {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "TERM_INPUT_SOURCE_HELPER=1")
	out, err := cmd.CombinedOutput()
	text := string(out)
	if err != nil {
		if !strings.Contains(text, "not available") {
			t.Fatalf("helper failed: %v\n%s", err, text)
		}
		return
	}
	if !strings.Contains(text, "id:") || !strings.Contains(text, "name:") {
		t.Fatalf("helper output = %q", text)
	}
}
