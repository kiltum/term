//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package pty

import (
	"os"

	"golang.org/x/sys/unix"
)

// killGroup terminates the child's process group. The child is started as a
// session leader (Setsid), so its pid is also its process-group id and a
// negative pid reaches every descendant still attached to the terminal.
func killGroup(p *os.Process) error {
	if p == nil {
		return nil
	}
	if err := unix.Kill(-p.Pid, unix.SIGKILL); err == nil {
		return nil
	}
	return p.Kill()
}
