//go:build !darwin

package platform

// InstallKeyChordHandler is a no-op where the platform key path already
// delivers these chords.
func InstallKeyChordHandler(func(KeyChord) bool) {}
