// Package platform provides the OS-facing side effects the UI needs for
// untrusted terminal output: confirmation dialogs (OSC 52 writes and unsafe
// paste), a text prompt (the search query), desktop notifications (OSC 9/777)
// and the audible bell.
//
// It is an app-layer package. The macOS implementation shells out to
// /usr/bin/osascript without cgo and never interpolates untrusted text into an
// AppleScript source string: text is passed as a separate argv value and the
// script reads it with "item N of argv". Other platforms return ErrUnsupported.
//
// PromptText is a package function rather than a System method so adding the
// search prompt does not break existing Prompter or System implementations and
// test doubles. Every effect is safe to call from a goroutine. The UI must not
// call these from the Gio event loop directly because they block for the
// duration of the prompt or process; see the package documentation on Default.
package platform

import (
	"context"
	"errors"
)

// Prompter asks the user a yes/no question.
type Prompter interface {
	// Confirm shows title and message and reports whether the user approved.
	// It blocks until the user answers or the platform timeout expires.
	Confirm(title, message string) (bool, error)
}

// System is the complete set of OS effects the UI performs on behalf of the
// terminal core.
type System interface {
	Prompter

	// Notify shows a desktop notification. title should identify the session;
	// body is untrusted terminal text.
	Notify(title, body string) error

	// Beep plays the system alert sound.
	Beep() error

	// OpenURL opens an already policy-checked http, https or mailto URL with
	// the operating system's default handler.
	OpenURL(url string) error
}

// ErrUnsupported is returned by the non-macOS fallback for every effect. The
// UI should log it once and otherwise continue without the effect.
var ErrUnsupported = errors.New("platform: not supported on this operating system")

// commandRunner runs name with args and returns stdout. It is the seam tests
// use to observe argument construction without invoking the OS.
type commandRunner func(ctx context.Context, name string, args ...string) ([]byte, error)
