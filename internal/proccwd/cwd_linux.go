//go:build linux

package proccwd

import (
	"fmt"
	"os"
)

// Get returns pid's current working directory through /proc.
func Get(pid int) (string, error) {
	if pid <= 0 {
		return "", fmt.Errorf("proccwd: invalid pid %d", pid)
	}
	dir, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", pid))
	if err != nil {
		return "", fmt.Errorf("proccwd: cwd for pid %d: %w", pid, err)
	}
	return dir, nil
}
