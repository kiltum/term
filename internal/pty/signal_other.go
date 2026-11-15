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
