//go:build darwin && !cgo

package proccwd

// Get reports ErrUnsupported without cgo; callers fall back to OSC 7.
func Get(int) (string, error) { return "", ErrUnsupported }
