//go:build darwin

package platform

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type recordingRunner struct {
	calls    int
	name     string
	args     []string
	hasLimit bool
	deadline time.Time
	stdout   string
	err      error
}

func (r *recordingRunner) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	r.calls++
	r.name = name
	r.args = append([]string(nil), args...)
	r.deadline, r.hasLimit = ctx.Deadline()
	return []byte(r.stdout), r.err
}

func TestConfirmArgsPassUntrustedTextAsArgv(t *testing.T) {
	title := `x"; do shell script "touch /tmp/pwned"; --`
	message := `$(whoami) '\''`
	args := confirmArgs(title, message)

	wantPrefix := []string{"-e", confirmScript, "--", title, message}
	if len(args) != len(wantPrefix) {
		t.Fatalf("args = %q", args)
	}
	for i := range wantPrefix {
		if args[i] != wantPrefix[i] {
			t.Fatalf("args[%d] = %q, want %q", i, args[i], wantPrefix[i])
		}
	}
	if strings.Contains(confirmScript, title) || strings.Contains(confirmScript, message) {
		t.Fatal("untrusted text leaked into the AppleScript source")
	}
	if args[2] != "--" {
		t.Fatal("osascript arguments must follow -- so text is positional")
	}
}

func TestNotifyArgsPassUntrustedTextAsArgv(t *testing.T) {
	title := "term — bash"
	body := `"; display dialog "pwned"; --`
	args := notifyArgs(title, body)

	want := []string{"-e", notifyScript, "--", title, body}
	if len(args) != len(want) {
		t.Fatalf("args = %q", args)
	}
	for i := range want {
		if args[i] != want[i] {
			t.Fatalf("args[%d] = %q, want %q", i, args[i], want[i])
		}
	}
	if strings.Contains(notifyScript, body) {
		t.Fatal("untrusted text leaked into the AppleScript source")
	}
}

func TestBeepArgs(t *testing.T) {
	args := beepArgs()
	if len(args) != 2 || args[0] != "-e" || args[1] != beepScript {
		t.Fatalf("beepArgs = %q", args)
	}
}

func TestConfirmApproved(t *testing.T) {
	r := &recordingRunner{stdout: "OK\n"}
	sys := &darwinSystem{run: r.run}

	ok, err := sys.Confirm("\x1bBad\x07", "line1\nline2\u202e")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("Confirm should report approval for OK")
	}
	if r.name != osascriptPath {
		t.Fatalf("command = %q", r.name)
	}
	if got := r.args[3]; got != "Bad" {
		t.Fatalf("sanitized title = %q, want %q", got, "Bad")
	}
	if got := r.args[4]; got != "line1line2" {
		t.Fatalf("sanitized message = %q, want %q", got, "line1line2")
	}
}

func TestConfirmCanceled(t *testing.T) {
	r := &recordingRunner{stdout: "Cancel\n"}
	sys := &darwinSystem{run: r.run}

	ok, err := sys.Confirm("term", "sure?")
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("Confirm should report false for Cancel")
	}
}

func TestConfirmEmptyTitleDefaults(t *testing.T) {
	r := &recordingRunner{stdout: "OK\n"}
	sys := &darwinSystem{run: r.run}

	if _, err := sys.Confirm("", "message"); err != nil {
		t.Fatal(err)
	}
	if got := r.args[3]; got != defaultTitle {
		t.Fatalf("title = %q, want %q", got, defaultTitle)
	}
}

func TestConfirmErrorWrapped(t *testing.T) {
	r := &recordingRunner{err: errors.New("boom")}
	sys := &darwinSystem{run: r.run}

	ok, err := sys.Confirm("term", "message")
	if ok {
		t.Fatal("Confirm should not report approval on error")
	}
	if err == nil || !strings.Contains(err.Error(), "platform: confirm") {
		t.Fatalf("err = %v", err)
	}
}

func TestConfirmHasTimeout(t *testing.T) {
	r := &recordingRunner{stdout: "OK\n"}
	sys := &darwinSystem{run: r.run}

	if _, err := sys.Confirm("term", "message"); err != nil {
		t.Fatal(err)
	}
	if !r.hasLimit {
		t.Fatal("Confirm should pass a context deadline to the command")
	}
	if remaining := time.Until(r.deadline); remaining > confirmTimeout || remaining < confirmTimeout-time.Minute {
		t.Fatalf("deadline in %v, want about %v", remaining, confirmTimeout)
	}
}

func TestNotifySanitizesAndWrapperError(t *testing.T) {
	r := &recordingRunner{}
	sys := &darwinSystem{run: r.run}

	if err := sys.Notify("", "build\r\ndone\x1b"); err != nil {
		t.Fatal(err)
	}
	if got := r.args[3]; got != defaultTitle {
		t.Fatalf("title = %q, want %q", got, defaultTitle)
	}
	if got := r.args[4]; got != "builddone" {
		t.Fatalf("body = %q, want %q", got, "builddone")
	}

	r.err = errors.New("boom")
	if err := sys.Notify("term", "body"); err == nil || !strings.Contains(err.Error(), "platform: notify") {
		t.Fatalf("err = %v", err)
	}
}

func TestBeep(t *testing.T) {
	r := &recordingRunner{}
	sys := &darwinSystem{run: r.run}

	if err := sys.Beep(); err != nil {
		t.Fatal(err)
	}
	if r.name != osascriptPath || len(r.args) != 2 || r.args[1] != beepScript {
		t.Fatalf("beep invoked %q %q", r.name, r.args)
	}

	r.err = errors.New("boom")
	if err := sys.Beep(); err == nil || !strings.Contains(err.Error(), "platform: beep") {
		t.Fatalf("err = %v", err)
	}
}

func TestDefaultDarwin(t *testing.T) {
	sys := Default()
	if sys == nil {
		t.Fatal("Default returned nil")
	}
	if _, ok := sys.(*darwinSystem); !ok {
		t.Fatalf("Default = %T, want *darwinSystem", sys)
	}
}
