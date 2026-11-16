//go:build !darwin

package platform

// WindowFrame is only implemented by the macOS backend.
func WindowFrame() (Frame, error) { return Frame{}, ErrUnsupported }

// SetWindowFrame is only implemented by the macOS backend.
func SetWindowFrame(Frame) error { return ErrUnsupported }
