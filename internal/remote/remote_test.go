package remote

import (
	"bufio"
	"bytes"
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

func TestAuthFailureDetection(t *testing.T) {
	cases := map[string]bool{
		"user@host: Permission denied (publickey,password).": true,
		"Authentication failed.":                             true,
		"Host key verification failed.":                      true,
		"bash: line 1: term-headless: command not found":     false,
		"ssh: connect to host x port 22: Connection refused": false,
	}
	for stderr, want := range cases {
		if got := authFailure(stderr); got != want {
			t.Fatalf("authFailure(%q) = %v, want %v", stderr, got, want)
		}
	}
}
