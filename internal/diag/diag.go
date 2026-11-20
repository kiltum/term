//go:build unix

// Package diag captures a hung process's goroutine stacks on SIGUSR1. The
// signal handler runs on its own goroutine, so it works even when the UI or
// core event loop is stuck, and the process keeps running while the dump is
// written. Start it from main before any UI or protocol loop.
package diag

import (
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/kiltum/term/internal/version"
)

// maxDump bounds a pathological stack dump (for example a goroutine flood).
const maxDump = 64 << 20

// Enabled is set to "1" by the linker in diagnostic builds (make local, or
// make package DIAG=1). Release packages leave it empty, so SIGUSR1 keeps its
// default action there.
var Enabled = ""

// Install starts the SIGUSR1 handler in a diagnostic build. It is safe to call
// once per process and does nothing otherwise.
func Install() {
	if Enabled == "" {
		return
	}
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGUSR1)
	go func() {
		for range ch {
			path, err := Dump()
			if err != nil {
				slog.Warn("diagnostic dump failed", "err", err)
				continue
			}
			slog.Warn("diagnostic dump written", "path", path, "pid", os.Getpid())
		}
	}()
}

// Dump writes the identity of the process and every goroutine stack to a
// predictable file and returns its path. The file is private (0600); on macOS
// the directory is the per-user temporary directory, which
// `getconf DARWIN_USER_TEMP_DIR` prints.
func Dump() (string, error) {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) || len(buf) >= maxDump {
			buf = buf[:n]
			break
		}
		buf = make([]byte, len(buf)*2)
	}
	path := DumpPath()
	header := fmt.Sprintf("%s\npid %d\nargs %q\nwhen %s\n\n",
		version.String(), os.Getpid(), os.Args, time.Now().UTC().Format(time.RFC3339))
	if err := os.WriteFile(path, append([]byte(header), buf...), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// DumpPath is where Dump writes for the current process.
func DumpPath() string {
	return filepath.Join(os.TempDir(), fmt.Sprintf("term-stack-%d.txt", os.Getpid()))
}
