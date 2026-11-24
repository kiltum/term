package transport

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRuntimeDirIsPrivate(t *testing.T) {
	root, err := os.MkdirTemp("/tmp", "term-xdg-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	t.Setenv("XDG_RUNTIME_DIR", root)
	dir, err := RuntimeDir()
	if err != nil {
		t.Fatal(err)
	}
	if dir != filepath.Join(root, "term") {
		t.Fatalf("RuntimeDir = %q", dir)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o700 {
		t.Fatalf("mode = %o, want 700", got)
	}
	if _, err := SocketPath(); err != nil {
		t.Fatal(err)
	}
}

func TestListenPeerAndCleanup(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "core.sock")
	ln, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("socket mode = %o, want 600", got)
	}

	client, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := ln.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if err := CheckPeer(server); err != nil {
		t.Fatalf("CheckPeer: %v", err)
	}

	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("socket survived close: %v", err)
	}
}

func TestListenRefusesLiveSocket(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "core.sock")
	ln, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if _, err := Listen(path); !errors.Is(err, ErrInUse) {
		t.Fatalf("second listen = %v, want ErrInUse", err)
	}
}

func TestListenRemovesStaleSocket(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "core.sock")
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	if err := stale.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("stale socket missing: %v", err)
	}
	ln, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
}

func TestLock(t *testing.T) {
	root := t.TempDir()
	first, err := AcquireLock(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AcquireLock(root); !errors.Is(err, ErrInUse) {
		t.Fatalf("second lock = %v, want ErrInUse", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := AcquireLock(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestAcquireLockWait(t *testing.T) {
	root := t.TempDir()
	first, err := AcquireLock(root)
	if err != nil {
		t.Fatal(err)
	}
	released := make(chan struct{})
	go func() {
		time.Sleep(100 * time.Millisecond)
		_ = first.Close()
		close(released)
	}()
	second, err := AcquireLockWait(root, time.Second)
	if err != nil {
		t.Fatalf("AcquireLockWait: %v", err)
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	<-released

	third, err := AcquireLock(root)
	if err != nil {
		t.Fatal(err)
	}
	defer third.Close()
	if _, err := AcquireLockWait(root, 50*time.Millisecond); !errors.Is(err, ErrInUse) {
		t.Fatalf("short AcquireLockWait = %v, want ErrInUse", err)
	}
}

func TestPeerUIDTimeoutDoesNotHang(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "core.sock")
	ln, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	done := make(chan struct{})
	go func() {
		conn, err := net.DialTimeout("unix", path, time.Second)
		if err == nil {
			_ = conn.Close()
		}
		close(done)
	}()
	if _, err := ln.AcceptUnix(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("dial hung")
	}
}
