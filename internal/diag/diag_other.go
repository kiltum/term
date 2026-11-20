//go:build !unix

// Package diag is a no-op where SIGUSR1 does not exist.
package diag

import "errors"

// Install does nothing on this platform.
func Install() {}

// Dump reports that stack dumps are unavailable.
func Dump() (string, error) { return "", ErrUnsupported }

// DumpPath is empty on this platform.
func DumpPath() string { return "" }

// ErrUnsupported reports a platform without SIGUSR1.
var ErrUnsupported = errors.New("diag: stack dumps need a Unix signal")
