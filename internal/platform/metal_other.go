//go:build !darwin

package platform

// MetalAvailable is always true where Metal is not the backend; the OpenGL
// fallback build target exists only on macOS.
func MetalAvailable() bool { return true }
