package main

import (
	"os"
	"time"

	"github.com/kiltum/term/internal/config"
)

// configWatchDebounce coalesces the multiple writes editors make while saving.
const configWatchDebounce = 250 * time.Millisecond

type configSignature struct {
	exists bool
	mod    time.Time
	size   int64
}

func statConfig(path string) configSignature {
	info, err := os.Stat(path)
	if err != nil {
		return configSignature{}
	}
	return configSignature{exists: true, mod: info.ModTime(), size: info.Size()}
}

// watchConfigFile polls path and calls reload after a settled change. It is
// advisory: a read or validation failure in reload leaves the old settings
// live, and the watcher does not retry until the file changes again. enabled is
// consulted each tick so [reload] watch = false stops applying changes without
// stopping the goroutine (a manual reload can turn it back on).
func watchConfigFile(path string, stop <-chan struct{}, enabled func() bool, reload func()) {
	watchConfigFileEvery(path, time.Second, stop, enabled, reload)
}

func watchConfigFileEvery(path string, interval time.Duration, stop <-chan struct{}, enabled func() bool, reload func()) {
	if path == "" {
		path = config.DefaultPath()
	}
	if path == "" || reload == nil {
		return
	}
	if interval <= 0 {
		interval = time.Second
	}
	if enabled == nil {
		enabled = func() bool { return true }
	}
	watchConfigFrom(path, interval, statConfig(path), stop, enabled, reload)
}

// watchConfigFrom runs the poll loop against an initial signature. Tests pass
// the signature explicitly so they do not need a startup sleep.
func watchConfigFrom(path string, interval time.Duration, sig configSignature, stop <-chan struct{}, enabled func() bool, reload func()) {
	for {
		select {
		case <-stop:
			return
		case <-time.After(interval):
		}
		if !enabled() {
			sig = statConfig(path)
			continue
		}
		next := statConfig(path)
		if next == sig {
			continue
		}
		// An editor may still be writing. Record what we saw, wait for the
		// write burst to settle, then apply the final state once.
		sig = next
		if !next.exists {
			continue
		}
		select {
		case <-stop:
			return
		case <-time.After(configWatchDebounce):
		}
		stable := statConfig(path)
		sig = stable
		if !stable.exists {
			continue
		}
		reload()
	}
}
