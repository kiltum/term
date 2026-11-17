// Package launch finds or starts the per-user core process and returns the
// socket a UI client should dial. It is the only place that daemonizes the
// core; clients and workers never spawn another core.
package launch

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/kiltum/term/internal/transport"
)

// EnsureCore returns the core socket path, starting a detached __core process
// when no live core is listening. configPath may be empty for the default
// config.
func EnsureCore(configPath string) (string, error) {
	path, _, err := ensureCore(configPath, nil, false)
	return path, err
}

// RunningCore returns the core socket when a live core is listening. It does
// not start one, so an explicit attach to an unknown session does not leave an
// empty core behind.
func RunningCore() (string, bool, error) {
	path, err := transport.SocketPath()
	if err != nil {
		return "", false, err
	}
	return path, coreAlive(path), nil
}

// EnsureCoreCommand starts a private core whose sessions run command with args
// instead of the configured shell. Unlike the per-user core, this core is owned
// by the caller: stop terminates it. The caller is expected to use a private
// runtime directory so it cannot collide with the per-user core.
func EnsureCoreCommand(configPath, command string, args []string) (string, func(), error) {
	extra := []string{"-exec", command}
	if len(args) > 0 {
		extra = append(extra, "--")
		extra = append(extra, args...)
	}
	return ensureCore(configPath, extra, true)
}

func ensureCore(configPath string, extraArgs []string, owned bool) (string, func(), error) {
	path, err := transport.SocketPath()
	if err != nil {
		return "", func() {}, err
	}
	if !owned && coreAlive(path) {
		return path, func() {}, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", func() {}, fmt.Errorf("launch: executable: %w", err)
	}
	args := []string{"__core"}
	if configPath != "" {
		args = append(args, "-config", configPath)
	}
	args = append(args, extraArgs...)
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdin = nil
	out := openCoreLog()
	defer func() {
		if out != nil {
			_ = out.Close()
		}
	}()
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Start(); err != nil {
		return "", func() {}, fmt.Errorf("launch: start core: %w", err)
	}
	stop := func() {}
	if owned {
		done := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(done)
		}()
		stop = func() {
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			<-done
		}
	} else {
		_ = cmd.Process.Release()
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if coreAlive(path) {
			return path, stop, nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	// A core may have won the race and be listening on a stale-but-valid
	// socket; check once more before reporting failure.
	if coreAlive(path) {
		return path, stop, nil
	}
	stop()
	return "", func() {}, errors.New("launch: core did not become ready")
}

// CoreLogPath returns the diagnostic log used by a detached core, or empty
// when the runtime directory is unavailable.
func CoreLogPath() string {
	dir, err := transport.RuntimeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "core.log")
}

func openCoreLog() *os.File {
	path := CoreLogPath()
	if path == "" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil
	}
	return f
}

// coreAlive probes the Unix socket without performing a protocol handshake.
func coreAlive(path string) bool {
	conn, err := net.DialTimeout("unix", path, 150*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}
