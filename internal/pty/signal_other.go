//go:build !(darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris)

package pty

import "os"

// killGroup falls back to killing the child alone on platforms without
// process groups.
func killGroup(p *os.Process) error {
	if p == nil {
		return nil
	}
	return p.Kill()
}

// KillGroupPID terminates the process group led by pid. It is used when a
// wedged worker process must be killed without its PTY child surviving.
func KillGroupPID(pid int) error {
	if pid <= 0 {
		return nil
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return killGroup(p)
}
