//go:build !darwin

package platform

// unsupportedSystem is the fallback for platforms without an effect backend
// yet. Every call reports ErrUnsupported so the UI can log it and continue.
type unsupportedSystem struct{}

// Default returns the fallback implementation.
func Default() System {
	return unsupportedSystem{}
}

// Confirm always reports ErrUnsupported.
func (unsupportedSystem) Confirm(string, string) (bool, error) {
	return false, ErrUnsupported
}

// Notify always reports ErrUnsupported.
func (unsupportedSystem) Notify(string, string) error {
	return ErrUnsupported
}

// Beep always reports ErrUnsupported.
func (unsupportedSystem) Beep() error {
	return ErrUnsupported
}

// OpenURL always reports ErrUnsupported.
func (unsupportedSystem) OpenURL(string) error { return ErrUnsupported }

// PromptText always reports ErrUnsupported.
func PromptText(string, string) (string, bool, error) {
	return "", false, ErrUnsupported
}

// Alert always reports ErrUnsupported.
func Alert(string, string) error { return ErrUnsupported }

// SetInstallCLIHandler is a no-op where there is no application menu.
func SetInstallCLIHandler(func()) {}

// InstallCLIMenu is a no-op where there is no application menu.
func InstallCLIMenu() {}

// CurrentInputSource reports no input source where the platform has none.
func CurrentInputSource() (id, name string, ok bool) { return "", "", false }

// SetInputSourceChangeHandler is a no-op where there is no input-source API.
func SetInputSourceChangeHandler(func(string, string)) {}

// QueryInputSource is a no-op where there is no input-source API.
func QueryInputSource() {}

// RunInputSourceLoop is a no-op where there is no input-source API.
func RunInputSourceLoop() {}

// DisablePressAndHold is a no-op where the window system has no accent picker.
func DisablePressAndHold() {}

// SetReopenHandler is a no-op where the window system has no reopen
// notification.
func SetReopenHandler(func()) {}

// SetAppIcon reports ErrUnsupported on platforms without a runtime app icon.
func SetAppIcon([]byte) error { return ErrUnsupported }

// RunOnMain runs fn directly where there is no AppKit main queue.
func RunOnMain(fn func()) {
	if fn != nil {
		fn()
	}
}
