package remote

import (
	"bufio"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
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

func TestRemoteCommandResolvesBareName(t *testing.T) {
	got := remoteCommand(Target{Host: "h"})
	for _, want := range []string{
		"/bin/sh -c ",
		`t='term-headless'`,
		`\$HOME/.local/bin`,
		`exec \"\$t\" '__remote-proxy'`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("remote command lacks %q:\n%s", want, got)
		}
	}
}

func TestRemoteCommandExplicitPathAndEnv(t *testing.T) {
	got := remoteCommand(Target{
		Host: "h", Term: "/opt/term app", Config: "/tmp/a b",
		Env: []string{"A=1", "B=x y"},
	})
	want := "exec env 'A=1' 'B=x y' '/opt/term app' '__remote-proxy' '-config' '/tmp/a b'"
	if got != want {
		t.Fatalf("remote command =\n%s\nwant\n%s", got, want)
	}
}

func TestRemoteCommandFindsLocalInstall(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nprintf 'found:%s\\n' \"$1\"\n"
	if err := os.WriteFile(filepath.Join(bin, "term-headless"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	cmd := exec.Command("/bin/sh", "-c", remoteCommand(Target{Host: "h"}))
	cmd.Env = append(os.Environ(), "PATH=/usr/bin:/bin")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("remote command failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "found:__remote-proxy") {
		t.Fatalf("remote command output = %q", out)
	}
}
