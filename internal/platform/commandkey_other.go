//go:build !darwin

package platform

// InstallCommandKeyHandler is a no-op where the platform key path already
// delivers these chords.
func InstallCommandKeyHandler(func(CommandKey)) {}
