//go:build darwin

package platform

import (
	"context"
	"errors"
	"image"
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

func TestPromptArgsPassUntrustedTextAsArgv(t *testing.T) {
	title := `x"; do shell script "touch /tmp/pwned"; --`
	message := `$(whoami) '\''`
	args := promptArgs(title, message)

	want := []string{"-e", promptScript, "--", title, message}
	if len(args) != len(want) {
		t.Fatalf("args = %q", args)
	}
	for i := range want {
		if args[i] != want[i] {
			t.Fatalf("args[%d] = %q, want %q", i, args[i], want[i])
		}
	}
	if strings.Contains(promptScript, title) || strings.Contains(promptScript, message) {
		t.Fatal("untrusted text leaked into the AppleScript source")
	}
	if args[2] != "--" {
		t.Fatal("osascript arguments must follow -- so text is positional")
	}
	if !strings.Contains(promptScript, "default answer") {
		t.Fatal("prompt script must offer an editable default answer")
	}
	if !strings.Contains(promptScript, "on error number -128") {
		t.Fatal("prompt script must map AppleScript cancellation (-128)")
	}
}

func TestPromptTextReturnsSanitizedAnswer(t *testing.T) {
	r := &recordingRunner{stdout: "OK\n  needle\x1b[31m\n"}
	got, ok, err := promptTextWith(r.run, "\x1bterm", "Find:\x07")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("PromptText should report ok for an accepted answer")
	}
	if want := "  needle[31m"; got != want {
		t.Fatalf("answer = %q, want %q", got, want)
	}
	if r.name != osascriptPath {
		t.Fatalf("command = %q", r.name)
	}
	if got := r.args[3]; got != "term" {
		t.Fatalf("sanitized title = %q, want %q", got, "term")
	}
	if got := r.args[4]; got != "Find:" {
		t.Fatalf("sanitized message = %q, want %q", got, "Find:")
	}
	if !r.hasLimit {
		t.Fatal("PromptText should pass a context deadline to the command")
	}
	if remaining := time.Until(r.deadline); remaining > confirmTimeout || remaining < confirmTimeout-time.Minute {
		t.Fatalf("deadline in %v, want about %v", remaining, confirmTimeout)
	}
}

func TestPromptTextEmptyTitleDefaults(t *testing.T) {
	r := &recordingRunner{stdout: "OK\n\n"}
	got, ok, err := promptTextWith(r.run, "", "Find:")
	if err != nil {
		t.Fatal(err)
	}
	if !ok || got != "" {
		t.Fatalf("PromptText = %q, %t, want empty accepted answer", got, ok)
	}
	if got := r.args[3]; got != defaultTitle {
		t.Fatalf("title = %q, want %q", got, defaultTitle)
	}
}

func TestPromptTextCanceled(t *testing.T) {
	r := &recordingRunner{stdout: "CANCEL\n"}
	got, ok, err := promptTextWith(r.run, "term", "Find:")
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("PromptText should report not ok for cancellation")
	}
	if got != "" {
		t.Fatalf("cancel answer = %q, want empty", got)
	}
}

func TestPromptTextErrorWrapped(t *testing.T) {
	r := &recordingRunner{err: errors.New("boom")}
	got, ok, err := promptTextWith(r.run, "term", "Find:")
	if ok || got != "" {
		t.Fatalf("PromptText = %q, %t on error", got, ok)
	}
	if err == nil || !strings.Contains(err.Error(), "platform: prompt") {
		t.Fatalf("err = %v", err)
	}
}

func TestPromptTextUnexpectedOutputIsAnError(t *testing.T) {
	r := &recordingRunner{stdout: "surprise\n"}
	if _, ok, err := promptTextWith(r.run, "term", "Find:"); ok || err == nil {
		t.Fatalf("PromptText = %t, %v; want an error", ok, err)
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

func TestColorGlyph(t *testing.T) {
	img, ok := ColorGlyph("😀", 34, 34, "")
	if !ok {
		t.Fatal("system color emoji rasterization failed")
	}
	rgba := img.(*image.RGBA)
	if rgba.Bounds().Dx() != 34 || rgba.Bounds().Dy() != 34 {
		t.Fatalf("image bounds = %v", rgba.Bounds())
	}
	opaque, colored := 0, 0
	for i := 0; i < len(rgba.Pix); i += 4 {
		if rgba.Pix[i+3] != 0 {
			opaque++
			if rgba.Pix[i] != rgba.Pix[i+1] || rgba.Pix[i+1] != rgba.Pix[i+2] {
				colored++
			}
		}
	}
	if opaque == 0 || colored == 0 {
		t.Fatalf("emoji pixels: opaque=%d colored=%d", opaque, colored)
	}
	if _, ok := ColorGlyph("A", 34, 34, ""); ok {
		t.Fatal("plain text was rasterized as a color emoji")
	}
}

func TestColorGlyphOrientation(t *testing.T) {
	// The Ukrainian flag is blue on top and yellow below. Counting the halves
	// catches a vertically flipped or clipped bitmap deterministically.
	img, ok := ColorGlyph("🇺🇦", 34, 35, "")
	if !ok {
		t.Fatal("flag emoji rasterization failed")
	}
	rgba := img.(*image.RGBA)
	topBlue, bottomBlue, topYellow, bottomYellow := 0, 0, 0, 0
	for y := 0; y < 35; y++ {
		for x := 0; x < 34; x++ {
			i := y*rgba.Stride + x*4
			r, g, b, a := rgba.Pix[i], rgba.Pix[i+1], rgba.Pix[i+2], rgba.Pix[i+3]
			if a < 20 {
				continue
			}
			blue := b > r && b > g
			yellow := r > 100 && g > 100 && b < 100
			if y < 17 {
				if blue {
					topBlue++
				}
				if yellow {
					topYellow++
				}
			} else {
				if blue {
					bottomBlue++
				}
				if yellow {
					bottomYellow++
				}
			}
		}
	}
	if topBlue <= bottomBlue || bottomYellow <= topYellow {
		t.Fatalf("emoji orientation: top blue=%d yellow=%d, bottom blue=%d yellow=%d",
			topBlue, topYellow, bottomBlue, bottomYellow)
	}
}

func TestSilenceUnhandledSelectors(t *testing.T) {
	// Idempotent; the app calls it from Default on every window.
	silenceUnhandledSelectors()
	silenceUnhandledSelectors()
	if !selectorOverrideInstalled() {
		t.Fatal("NSWindow doCommandBySelector override is not installed")
	}
}

func TestReopenHandler(t *testing.T) {
	called := 0
	SetReopenHandler(func() { called++ })
	termGoReopen()
	if called != 1 {
		t.Fatalf("reopen handler called %d times", called)
	}
	SetReopenHandler(nil)
	termGoReopen()
	if called != 1 {
		t.Fatal("nil reopen handler was called")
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

func TestOpenURLUsesArgvAndSchemePolicy(t *testing.T) {
	r := &recordingRunner{}
	sys := &darwinSystem{run: r.run}
	if err := sys.OpenURL("https://example.com/a?b=c"); err != nil {
		t.Fatal(err)
	}
	if r.name != openPath || len(r.args) != 1 || r.args[0] != "https://example.com/a?b=c" {
		t.Fatalf("open invoked %q %q", r.name, r.args)
	}
	if !r.hasLimit {
		t.Fatal("open has no timeout")
	}
	r.calls = 0
	for _, bad := range []string{"file:///etc/passwd", "javascript:alert(1)", "ftp://example.com", "not a url"} {
		if err := sys.OpenURL(bad); err == nil {
			t.Fatalf("opened %q", bad)
		}
	}
	if r.calls != 0 {
		t.Fatalf("open ran for a rejected URL")
	}
}

func TestSanitizeDialogTextKeepsLines(t *testing.T) {
	got := sanitizeDialogText("linked term\n\nexport PATH=\"x:$PATH\"\n\x1b[2J", 1024)
	if !strings.Contains(got, "linked term\n\nexport PATH=") {
		t.Fatalf("line breaks lost: %q", got)
	}
	if strings.Contains(got, "\x1b") {
		t.Fatalf("escape survived: %q", got)
	}
	if got := sanitizeDialogText("a\nb\nc", 3); strings.Count(got, "\n") > 1 {
		t.Fatalf("rune budget not applied: %q", got)
	}
}

func TestConfirmShowsLongLinkInFull(t *testing.T) {
	r := &recordingRunner{stdout: "OK\n"}
	sys := &darwinSystem{run: r.run}
	message := "open link? https://example.com/" + strings.Repeat("a", 1500)
	if _, err := sys.Confirm("term", message); err != nil {
		t.Fatal(err)
	}
	if len(r.args) < 5 || r.args[4] != message {
		t.Fatalf("confirm message was truncated or altered: len=%d", len(r.args[4]))
	}
}
