//go:build linux

package tui

import "golang.org/x/sys/unix"

// ioctlGet and ioctlSet are the termios ioctls on this platform.
const (
	ioctlGet = unix.TCGETS
	ioctlSet = unix.TCSETS
)
