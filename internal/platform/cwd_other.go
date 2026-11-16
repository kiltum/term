//go:build !darwin

package platform

import (
	"fmt"
	"os"
	"runtime"
)

// ProcessCWD returns the current working directory of a process on Linux.
// Other platforms report ErrUnsupported.
func ProcessCWD(pid int) (string, error) {
	if runtime.GOOS != "linux" {
		return "", ErrUnsupported
	}
	if pid <= 0 {
		return "", fmt.Errorf("platform: invalid pid %d", pid)
	}
	dir, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", pid))
	if err != nil {
		return "", fmt.Errorf("platform: cwd for pid %d: %w", pid, err)
	}
	return dir, nil
}
