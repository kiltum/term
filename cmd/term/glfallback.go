package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"

	"github.com/kiltum/term/internal/platform"
)

// glBinaryName is the OpenGL fallback build that sits next to term.
const glBinaryName = "term-gl"

// glActiveEnv marks the process as already the OpenGL build, so the fallback
// can never exec itself in a loop.
const glActiveEnv = "TERM_GL_ACTIVE"

// glSibling returns the fallback binary path next to exe.
func glSibling(exe string) string {
	return filepath.Join(filepath.Dir(exe), glBinaryName)
}

// glFallbackNeeded reports whether the UI should run the OpenGL build instead
// of the Metal one. It is the pure decision; see needsGLFallback for the OS and
// loop-guard checks.
func glFallbackNeeded(forceGL, metalAvailable bool) bool {
	return forceGL || !metalAvailable
}

// needsGLFallback reports whether this process should hand over to the OpenGL
// build: only on macOS, only when asked to or when Metal is unavailable, and
// never when this process already is the fallback.
func needsGLFallback(forceGL bool) bool {
	if runtime.GOOS != "darwin" || os.Getenv(glActiveEnv) != "" {
		return false
	}
	return glFallbackNeeded(forceGL, platform.MetalAvailable())
}

// execGL replaces this process with the OpenGL build next to the executable.
// A CLI symlink (e.g. ~/.local/bin/term -> term.app) makes os.Executable
// report the symlink, so the real path is resolved before looking for the
// sibling. On success it never returns.
func execGL() error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("OpenGL fallback: %w", err)
	}
	if resolved, rerr := filepath.EvalSymlinks(exe); rerr == nil {
		exe = resolved
	}
	path := glSibling(exe)
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("metal is unavailable and the OpenGL fallback %q was not found (build it with \"make build\" or reinstall term.app)", path)
	}
	env := append(os.Environ(), glActiveEnv+"=1")
	argv := append([]string{path}, os.Args[1:]...)
	if err := syscall.Exec(path, argv, env); err != nil {
		return fmt.Errorf("OpenGL fallback: %w", err)
	}
	return nil
}
