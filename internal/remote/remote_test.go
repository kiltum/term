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
