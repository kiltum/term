//go:build !darwin

package platform

// SetWindowOpacity is only implemented by the macOS backend.
func SetWindowOpacity(float64) error { return nil }
