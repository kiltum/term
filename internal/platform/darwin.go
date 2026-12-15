//go:build darwin

package platform

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kiltum/term/internal/policy"
)

const (
	osascriptPath = "/usr/bin/osascript"
	openPath      = "/usr/bin/open"

	// confirmTimeout bounds how long a confirmation dialog may wait for the
	// user. It is deliberately long; the dialog is modal and the goroutine is
	// expendable.
	confirmTimeout = 5 * time.Minute
	// effectTimeout bounds notifications and beeps, which never wait on input.
	effectTimeout = 10 * time.Second

	maxTitleRunes = 256
	// Oversized bodies are mostly link confirmations: an OSC 8 URI may be up
	// to 2048 bytes and must be shown in full so the user sees what opens.
	maxBodyRunes = 4096
	defaultTitle = "term"
)

// The AppleScript sources are constants and contain no untrusted text.
// Untrusted strings are passed after "--" and read back as items of argv, so a
// title such as `"; do shell script "rm -rf ~"` is data, never code.
const (
	confirmScript = `on run argv
	try
		set answer to display dialog (item 2 of argv) with title (item 1 of argv) buttons {"Cancel", "OK"} default button "OK" cancel button "Cancel"
		return button returned of answer
	on error number -128
		return "Cancel"
	end try
end run`

	notifyScript = `on run argv
	display notification (item 2 of argv) with title (item 1 of argv)
end run`

	beepScript = `beep`

	alertScript = `on run argv
	display alert (item 1 of argv) message (item 2 of argv)
end run`

	promptScript = `on run argv
	try
		set answer to display dialog (item 2 of argv) with title (item 1 of argv) default answer ""
		return "OK" & linefeed & (text returned of answer)
	on error number -128
		return "CANCEL"
	end try
end run`
)

// The prompt status protocol keeps the cancel sentinel on its own first line,
// so answer text can never be mistaken for cancellation.
const (
	promptStatusOK     = "OK"
	promptStatusCancel = "CANCEL"
	maxPromptRunes     = policy.DefaultMaxRunes
)

type darwinSystem struct {
	run commandRunner
}

// Default returns the macOS implementation backed by /usr/bin/osascript.
//
// Confirm, Notify and Beep each start their own process with their own
// context, so callers may run them from arbitrary goroutines. The UI should
// schedule them with "go system.Confirm(...)" (and handle the result through
// its event loop) rather than blocking FrameEvent.
func Default() System {
	// AppKit runs Ctrl+O/I/D through its text-editing selectors and beeps when
	// nothing answers; the terminal handles those keys itself.
	silenceUnhandledSelectors()
	return &darwinSystem{run: execRunner}
}

// execRunner runs one command, capturing stdout and stderr. The context is
// enforced by exec.CommandContext, which kills a hung osascript.
func execRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return stdout.Bytes(), fmt.Errorf("%s: %w: %s", name, err, msg)
		}
		return stdout.Bytes(), fmt.Errorf("%s: %w", name, err)
	}
	return stdout.Bytes(), nil
}

// Confirm shows a modal dialog. Untrusted title and message are sanitized and
// capped before they reach osascript and are passed as argv, not source.
func (s *darwinSystem) Confirm(title, message string) (bool, error) {
	title = normalizeTitle(title)
	message = policy.SanitizeText(message, maxBodyRunes)

	ctx, cancel := context.WithTimeout(context.Background(), confirmTimeout)
	defer cancel()

	out, err := s.run(ctx, osascriptPath, confirmArgs(title, message)...)
	if err != nil {
		return false, fmt.Errorf("platform: confirm: %w", err)
	}
	return strings.TrimSpace(string(out)) == "OK", nil
}

// Notify shows a desktop notification. The caller supplies a session label as
// title; the body is untrusted and is sanitized and capped.
func (s *darwinSystem) Notify(title, body string) error {
	title = normalizeTitle(title)
	body = policy.SanitizeText(body, maxBodyRunes)

	ctx, cancel := context.WithTimeout(context.Background(), effectTimeout)
	defer cancel()

	if _, err := s.run(ctx, osascriptPath, notifyArgs(title, body)...); err != nil {
		return fmt.Errorf("platform: notify: %w", err)
	}
	return nil
}

// Beep plays the system alert sound.
func (s *darwinSystem) Beep() error {
	ctx, cancel := context.WithTimeout(context.Background(), effectTimeout)
	defer cancel()

	if _, err := s.run(ctx, osascriptPath, beepArgs()...); err != nil {
		return fmt.Errorf("platform: beep: %w", err)
	}
	return nil
}

// OpenURL opens an http, https or mailto URL with the default macOS handler.
// The scheme is checked again here so a future caller cannot bypass the core's
// hyperlink policy.
func (s *darwinSystem) OpenURL(raw string) error {
	if !openableURL(raw) {
		return errors.New("platform: refusing to open a non-http(s)/mailto URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), effectTimeout)
	defer cancel()
	if _, err := s.run(ctx, openPath, raw); err != nil {
		return fmt.Errorf("platform: open url: %w", err)
	}
	return nil
}

func openableURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "mailto":
		return true
	default:
		return false
	}
}

// PromptText asks the user for a line of text, such as a search query.
//
// The title and message are sanitized and passed as argv, never interpolated
// into AppleScript source. ok is false when the user cancelled; a cancelled
// prompt is not an error. The returned text is sanitized and capped, so a
// control character typed or pasted into the dialog cannot leak into a search
// query or keybinding.
func PromptText(title, message string) (text string, ok bool, err error) {
	return promptTextWith(execRunner, title, message)
}

// promptTextWith is the test seam that lets tests observe argument
// construction without launching osascript.
func promptTextWith(run commandRunner, title, message string) (string, bool, error) {
	title = normalizeTitle(title)
	message = policy.SanitizeText(message, maxPromptRunes)

	ctx, cancel := context.WithTimeout(context.Background(), confirmTimeout)
	defer cancel()

	out, err := run(ctx, osascriptPath, promptArgs(title, message)...)
	if err != nil {
		return "", false, fmt.Errorf("platform: prompt: %w", err)
	}
	return parsePromptOutput(out)
}

// parsePromptOutput splits the two-line protocol the AppleScript uses: a status
// line followed by the answer. Any other output is an error and is not echoed,
// so a misbehaving helper cannot smuggle display text into an error message.
func parsePromptOutput(out []byte) (string, bool, error) {
	// osascript terminates the handler's return value with a newline.
	s := strings.TrimRight(string(out), "\r\n")
	switch {
	case s == promptStatusCancel:
		return "", false, nil
	case s == promptStatusOK:
		return "", true, nil
	case strings.HasPrefix(s, promptStatusOK+"\n"):
		text := strings.TrimPrefix(s, promptStatusOK+"\n")
		return policy.SanitizeText(text, maxPromptRunes), true, nil
	default:
		return "", false, errors.New("platform: prompt: unexpected osascript output")
	}
}

// normalizeTitle sanitizes title and substitutes a default when it is empty.
func normalizeTitle(title string) string {
	title = policy.SanitizeText(title, maxTitleRunes)
	if title == "" {
		return defaultTitle
	}
	return title
}

// confirmArgs returns the osascript arguments for a confirmation dialog. The
// text follows "--" so osascript passes it to the run handler untouched and
// never treats it as options or source.
func confirmArgs(title, message string) []string {
	return []string{"-e", confirmScript, "--", title, message}
}

// notifyArgs returns the osascript arguments for a notification.
func notifyArgs(title, body string) []string {
	return []string{"-e", notifyScript, "--", title, body}
}

// alertArgs returns the osascript arguments for a one-button message dialog.
func alertArgs(title, message string) []string {
	return []string{"-e", alertScript, "--", title, message}
}

// sanitizeDialogText keeps the line breaks of a local dialog message while
// sanitizing each line. Terminal output text must not carry newlines here, but
// multi-line reports from term itself (the install-cli result) should stay
// readable.
func sanitizeDialogText(message string, maxRunes int) string {
	lines := strings.Split(message, "\n")
	for i, line := range lines {
		if maxRunes <= 0 {
			lines = lines[:i]
			break
		}
		clean := policy.SanitizeText(line, maxRunes)
		maxRunes -= utf8.RuneCountInString(clean) + 1
		lines[i] = clean
	}
	return strings.Join(lines, "\n")
}

// Alert shows a one-button message dialog. Like PromptText it is a package
// function, so adding it does not grow the System interface. Call it from a
// goroutine: it blocks until the user dismisses the dialog.
func Alert(title, message string) error {
	title = normalizeTitle(title)
	message = sanitizeDialogText(message, maxBodyRunes)
	ctx, cancel := context.WithTimeout(context.Background(), confirmTimeout)
	defer cancel()
	if _, err := execRunner(ctx, osascriptPath, alertArgs(title, message)...); err != nil {
		return fmt.Errorf("platform: alert: %w", err)
	}
	return nil
}

// beepArgs returns the osascript arguments for a beep.
func beepArgs() []string {
	return []string{"-e", beepScript}
}

// promptArgs returns the osascript arguments for a text prompt. Like
// confirmArgs, untrusted text follows "--" and is read from argv.
func promptArgs(title, message string) []string {
	return []string{"-e", promptScript, "--", title, message}
}
