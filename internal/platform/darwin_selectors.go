//go:build darwin

package platform

/*
#cgo LDFLAGS: -framework AppKit -framework Foundation

void term_silence_unhandled_selectors(void);
void term_install_reopen_handler(void);
int term_selector_override_installed(void);
int term_set_app_icon(const void *bytes, int len);
*/
import "C"

import (
	"errors"
	"sync"
	"unsafe"
)

// silenceUnhandledSelectors installs the NSWindow override once per process.
func silenceUnhandledSelectors() {
	C.term_silence_unhandled_selectors()
	// Retry the reopen hook here as well: SetReopenHandler runs before any
	// window exists, and a later call is harmless.
	C.term_install_reopen_handler()
}

// selectorOverrideInstalled reports whether the NSWindow no-op selector is in
// place. Used by the platform test.
func selectorOverrideInstalled() bool {
	return C.term_selector_override_installed() != 0
}

var (
	iconOnce sync.Once
	iconErr  error
)

// SetAppIcon makes png the application (Dock) icon. It must be called on the
// AppKit main thread; the UI schedules it through Gio's Window.Run. Only the
// first call has an effect, since every window shares one icon.
func SetAppIcon(png []byte) error {
	iconOnce.Do(func() {
		if len(png) == 0 {
			iconErr = errors.New("platform: empty application icon")
			return
		}
		if C.term_set_app_icon(unsafe.Pointer(&png[0]), C.int(len(png))) == 0 {
			iconErr = errors.New("platform: application icon rejected")
		}
	})
	return iconErr
}

var (
	reopenMu sync.Mutex
	reopenFn func()
)

// SetReopenHandler installs the callback invoked when macOS asks the
// application to reopen (for example a Dock click with no visible windows).
// It is only meaningful when the app stays alive after the last window
// closes.
func SetReopenHandler(fn func()) {
	reopenMu.Lock()
	reopenFn = fn
	reopenMu.Unlock()
	C.term_install_reopen_handler()
}

//export termGoReopen
func termGoReopen() {
	reopenMu.Lock()
	fn := reopenFn
	reopenMu.Unlock()
	if fn != nil {
		fn()
	}
}
