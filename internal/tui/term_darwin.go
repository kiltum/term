//go:build darwin

package tui

import "golang.org/x/sys/unix"

// ioctlGet and ioctlSet are the termios ioctls on this platform.
const (
	ioctlGet = unix.TIOCGETA
	ioctlSet = unix.TIOCSETA
)
