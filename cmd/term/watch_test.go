package main

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestWatchConfigFileReloadsOnChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	defer close(stop)
	reloads := make(chan struct{}, 4)
	sig := statConfig(path)
	go watchConfigFrom(path, 5*time.Millisecond, sig, stop, func() bool { return true }, func() {
		select {
		case reloads <- struct{}{}:
		default:
		}
	})

	if err := os.WriteFile(path, []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reloads:
	case <-time.After(3 * time.Second):
		t.Fatal("config change did not trigger a reload")
	}
}

func TestWatchConfigFileHonorsWatchSetting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	defer close(stop)
	var enabled atomic.Bool
	reloads := make(chan struct{}, 4)
	sig := statConfig(path)
	go watchConfigFrom(path, 5*time.Millisecond, sig, stop, enabled.Load, func() {
		select {
		case reloads <- struct{}{}:
		default:
		}
	})

	if err := os.WriteFile(path, []byte("b"), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reloads:
		t.Fatal("watcher reloaded while [reload] watch was false")
	case <-time.After(150 * time.Millisecond):
	}

	enabled.Store(true)
	if err := os.WriteFile(path, []byte("c"), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reloads:
	case <-time.After(3 * time.Second):
		t.Fatal("enabling the watcher did not apply the next change")
	}
}
