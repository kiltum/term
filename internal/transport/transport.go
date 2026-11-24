// Package transport owns the local runtime path and Unix socket used by the
// terminal core. It is intentionally below the protocol and core packages:
// it only creates a private per-user directory, takes a single-core lock,
// listens on a 0600 Unix socket and exposes peer credential checks.
package transport

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// ErrInUse means another live core owns the runtime lock or socket.
var ErrInUse = errors.New("transport: core already running")

// RuntimeDir returns the per-user runtime directory, creating it if needed.
// It follows $XDG_RUNTIME_DIR when that is absolute and accessible, otherwise
// uses the user's temporary directory with a UID-specific name. The directory
// is forced to mode 0700 and must be owned by the current user.
func RuntimeDir() (string, error) {
	var dir string
	if xdg := os.Getenv("XDG_RUNTIME_DIR"); xdg != "" && filepath.IsAbs(xdg) {
		dir = filepath.Join(xdg, "term")
	} else {
		dir = filepath.Join(os.TempDir(), fmt.Sprintf("term-%d", os.Getuid()))
	}
	// macOS limits Unix socket paths to roughly 104 bytes. Nested XDG/TMPDIR
	// paths can exceed that, so fall back to a short per-user /tmp path.
	if len(filepath.Join(dir, "core.sock")) > 100 {
		dir = filepath.Join("/tmp", fmt.Sprintf("term-%d", os.Getuid()))
	}
	if err := ensurePrivateDir(dir); err != nil {
		return "", err
	}
	return dir, nil
}

// SocketPath returns the core socket path inside the runtime directory.
func SocketPath() (string, error) {
	dir, err := RuntimeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "core.sock"), nil
}

// Listen creates the core's Unix listener. A stale socket at path is removed
// after a failed connect; a live one returns ErrInUse. The socket is chmod
// 0600. The caller should hold the runtime Lock before calling Listen.
func Listen(path string) (*net.UnixListener, error) {
	if path == "" {
		return nil, errors.New("transport: empty socket path")
	}
	if err := ensurePrivateDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	if err := removeStale(path); err != nil {
		return nil, err
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("transport: listen %s: %w", path, err)
	}
	ln.SetUnlinkOnClose(true)
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("transport: chmod socket: %w", err)
	}
	return ln, nil
}

// removeStale distinguishes a live core from a leftover socket file. The
// connect probe closes immediately; a real core treats it as an empty client.
func removeStale(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("transport: stat socket: %w", err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("transport: %s exists and is not a socket", path)
	}
	conn, dialErr := net.DialTimeout("unix", path, 150*time.Millisecond)
	if dialErr == nil {
		_ = conn.Close()
		return ErrInUse
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("transport: remove stale socket: %w", err)
	}
	return nil
}

// PeerUID returns the effective UID of the process on the other end of conn.
func PeerUID(conn *net.UnixConn) (uint32, error) {
	if conn == nil {
		return 0, errors.New("transport: nil connection")
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		return 0, fmt.Errorf("transport: peer credentials: %w", err)
	}
	var (
		uid   uint32
		opErr error
	)
	if err := raw.Control(func(fd uintptr) {
		uid, opErr = peerUID(int(fd))
	}); err != nil {
		return 0, fmt.Errorf("transport: peer credentials: %w", err)
	}
	if opErr != nil {
		return 0, opErr
	}
	return uid, nil
}

// CheckPeer verifies that conn belongs to the current user.
func CheckPeer(conn *net.UnixConn) error {
	uid, err := PeerUID(conn)
	if err != nil {
		return err
	}
	if uid != uint32(os.Getuid()) {
		return fmt.Errorf("transport: peer uid %d is not %d", uid, os.Getuid())
	}
	return nil
}

// Lock serializes core startup for one runtime directory.
type Lock struct {
	f *os.File
}

// AcquireLockWait retries an exclusive lock for up to timeout. A core that is
// shutting down has already closed its listener but still holds the lock; a
// launcher that started in that window must wait for it instead of exiting.
func AcquireLockWait(dir string, timeout time.Duration) (*Lock, error) {
	deadline := time.Now().Add(timeout)
	for {
		lock, err := AcquireLock(dir)
		if err == nil || !errors.Is(err, ErrInUse) || time.Now().After(deadline) {
			return lock, err
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// AcquireLock takes an exclusive non-blocking lock in dir. It returns ErrInUse
// when another core holds it. The lock file is mode 0600.
func AcquireLock(dir string) (*Lock, error) {
	if err := ensurePrivateDir(dir); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "core.lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("transport: open lock: %w", err)
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("transport: chmod lock: %w", err)
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN) {
			return nil, ErrInUse
		}
		return nil, fmt.Errorf("transport: lock: %w", err)
	}
	return &Lock{f: f}, nil
}

// Close releases the core lock.
func (l *Lock) Close() error {
	if l == nil || l.f == nil {
		return nil
	}
	err := unix.Flock(int(l.f.Fd()), unix.LOCK_UN)
	cerr := l.f.Close()
	l.f = nil
	if err != nil {
		return err
	}
	return cerr
}
