package ui

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kiltum/term/internal/platform"
	"github.com/kiltum/term/vt"
)

const persistencePoll = time.Second

// currentDirectory returns the focused pane's shell directory. Process
// introspection is authoritative; OSC 7 is the fallback for platforms or
// sandboxes where it is unavailable, and the last known directory is the final
// fallback. It is safe to call after the last pane has closed.
func (a *appState) currentDirectory() string {
	if a.paneState != nil && a.sess != nil {
		if pid := a.sess.PID(); pid > 0 {
			if dir, err := platform.ProcessCWD(pid); err == nil && validDirectory(dir) {
				return dir
			}
		}
		var raw string
		a.sess.WithScreen(func(sc *vt.Screen) { raw = sc.CWD() })
		if dir := cwdFromOSC7(raw); dir != "" && validDirectory(dir) {
			return dir
		}
	}
	if a.cwd != "" && validDirectory(a.cwd) {
		return a.cwd
	}
	return a.opts.InitialWorkingDirectory
}

// trackDirectory reports a changed focused-pane directory to the app layer.
func (a *appState) trackDirectory(now time.Time) {
	if a.paneState == nil {
		return
	}
	if !a.lastDirCheck.IsZero() && now.Sub(a.lastDirCheck) < persistencePoll {
		return
	}
	a.lastDirCheck = now
	dir := a.currentDirectory()
	if dir == "" || dir == a.cwd {
		return
	}
	a.cwd = dir
	if a.opts.OnWorkingDirectory != nil {
		a.opts.OnWorkingDirectory(dir)
	}
}

// cwdFromOSC7 extracts an absolute path from OSC 7's file:// URI. The path may
// be percent-encoded; url.Parse decodes u.Path.
func cwdFromOSC7(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "file" {
		return ""
	}
	if u.Host != "" && u.Host != "localhost" {
		host, err := os.Hostname()
		if err != nil || !strings.EqualFold(u.Host, host) {
			return ""
		}
	}
	if !filepath.IsAbs(u.Path) {
		return ""
	}
	return u.Path
}

func validDirectory(dir string) bool {
	if dir == "" || !filepath.IsAbs(dir) {
		return false
	}
	info, err := os.Stat(dir)
	return err == nil && info.IsDir()
}
