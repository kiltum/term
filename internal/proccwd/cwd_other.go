//go:build !darwin && !linux

package proccwd

// Get reports ErrUnsupported on platforms without a process-cwd API.
func Get(int) (string, error) { return "", ErrUnsupported }
