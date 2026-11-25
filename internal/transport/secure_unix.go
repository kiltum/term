//go:build darwin || linux

package transport

import (
	"fmt"
	"os"
	"syscall"
)

// EnsurePrivateDir creates or validates a per-user private directory (0700,
// owned by the current user, not a symlink). Packages that place another
// socket beside the core use it before listening.
func EnsurePrivateDir(dir string) error { return ensurePrivateDir(dir) }

// ensurePrivateDir creates dir if needed and guarantees it is a real directory
// owned by the current user with no group/other permissions.
func ensurePrivateDir(dir string) error {
	if dir == "" {
		return fmt.Errorf("transport: empty runtime directory")
	}
	info, err := os.Lstat(dir)
	if err == nil {
		if err := checkPrivateDir(dir, info); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("transport: stat runtime directory: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("transport: create runtime directory: %w", err)
	}
	info, err = os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("transport: stat runtime directory: %w", err)
	}
	return checkPrivateDir(dir, info)
}

func checkPrivateDir(dir string, info os.FileInfo) error {
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("transport: runtime directory %s is a symlink", dir)
	}
	if !info.IsDir() {
		return fmt.Errorf("transport: runtime path %s is not a directory", dir)
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		return fmt.Errorf("transport: runtime directory %s is owned by uid %d, not %d", dir, st.Uid, os.Getuid())
	}
	if info.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("transport: chmod runtime directory: %w", err)
		}
	}
	return nil
}
