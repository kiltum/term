package remote

import (
	"bufio"
	"bytes"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestShellJoinQuotesEveryToken(t *testing.T) {
	got := shellJoin("/opt/term app", "__remote-proxy", "-config", "/tmp/a b'c")
	want := "'/opt/term app' '__remote-proxy' '-config' '/tmp/a b'\\''c'"
	if got != want {
		t.Fatalf("shellJoin = %q, want %q", got, want)
	}
}

func TestWaitPreambleSkipsShellNoise(t *testing.T) {
	r := bufio.NewReader(strings.NewReader("motd line\n" + Magic + "payload"))
	if err := waitPreamble(r, time.Second); err != nil {
		t.Fatalf("waitPreamble: %v", err)
	}
	rest := make([]byte, 7)
	if _, err := r.Read(rest); err != nil {
		t.Fatalf("read payload: %v", err)
	}
	if string(rest) != "payload" {
		t.Fatalf("payload = %q", rest)
	}
}

func TestWaitPreambleReportsEarlyEOF(t *testing.T) {
	r := bufio.NewReader(strings.NewReader("no marker here"))
	if err := waitPreamble(r, time.Second); err == nil {
		t.Fatal("waitPreamble accepted input without the marker")
	}
}

func TestWaitPreambleEnforcesByteLimit(t *testing.T) {
	data := bytes.Repeat([]byte("x"), preambleLimit+64)
	err := waitPreamble(bufio.NewReader(bytes.NewReader(data)), 10*time.Second)
	if err == nil || err.Error() != "remote proxy marker not found" {
		t.Fatalf("error = %v, want the byte-limit error", err)
	}
}

// TestConnectionArgsBatchMode pins the auth behavior: with a terminal ssh may
// prompt (password, one-time code, host key); without one it must fail fast.
func TestConnectionArgsBatchMode(t *testing.T) {
	target := Target{Host: "h", Port: 2222, SSHArgs: []string{"-J", "jump"}}
	withPrompts := connectionArgs(target, true)
	joined := strings.Join(withPrompts, " ")
	if strings.Contains(joined, "BatchMode") {
		t.Fatalf("prompting args carry BatchMode: %v", withPrompts)
	}
	if !strings.Contains(joined, "-p 2222") || !strings.Contains(joined, "-J jump") {
		t.Fatalf("args lost port or jump: %v", withPrompts)
	}
	noPrompts := connectionArgs(target, false)
	if !strings.Contains(strings.Join(noPrompts, " "), "-o BatchMode=yes") {
		t.Fatalf("non-interactive args lack BatchMode: %v", noPrompts)
	}
}

// TestSSHLevelFailure pins the hint trigger: ssh exiting 255 is an ssh-level
// failure (auth, connection, host key) and the remote command's status is
// passed through otherwise (127 for a missing binary). Exit statuses are
// locale-independent and need no environment changes.
func TestSSHLevelFailure(t *testing.T) {
	run := func(code string) error {
		t.Helper()
		return exec.Command("/bin/sh", "-c", "exit "+code).Run()
	}
	if !sshLevelFailure(run("255")) {
		t.Fatal("exit 255 was not treated as an ssh-level failure")
	}
	for _, code := range []string{"0", "1", "127"} {
		if sshLevelFailure(run(code)) {
			t.Fatalf("exit %s was treated as an ssh-level failure", code)
		}
	}
	var nilErr error
	if sshLevelFailure(nilErr) {
		t.Fatal("nil error reported as failure")
	}
}
