// Package proccwd reads another process's current working directory. The core
// uses it to inherit a shell's directory without requiring OSC 7 shell
// integration. Darwin uses libproc through cgo; Linux reads /proc. A no-cgo
// Darwin build reports ErrUnsupported and callers fall back to OSC 7.
package proccwd

import "errors"

// ErrUnsupported means this build cannot query another process's cwd.
var ErrUnsupported = errors.New("proccwd: process cwd is not supported on this build")
