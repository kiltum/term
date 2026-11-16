package main

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
)

// startupWorkingDir returns the directory a new session starts in. An explicit
// config working directory wins, then an inherited pane or saved directory. A
// GUI launch with neither has no meaningful inherited directory (LaunchServices
// gives the app "/"), so it starts in the user's home directory; a command-line
// launch keeps the invoking shell's directory.
func startupWorkingDir(configured, inherited string) string {
	if configured != "" {
		return configured
	}
	if isDirectory(inherited) {
		return inherited
	}
	cwd, _ := os.Getwd()
	home, _ := os.UserHomeDir()
	return chooseWorkingDir("", cwd, home, launchedFromBundle())
}

func isDirectory(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func chooseWorkingDir(configured, cwd, home string, bundled bool) string {
	if configured != "" {
		return configured
	}
	if (bundled || cwd == "" || cwd == "/") && home != "" {
		return home
	}
	if cwd != "" {
		return cwd
	}
	return home
}

// launchedFromBundle reports whether LaunchServices started this process from
// a .app bundle rather than a shell.
func launchedFromBundle() bool {
	return os.Getenv("__CFBundleIdentifier") != ""
}

// loginShell returns the user's account shell. A GUI launch does not inherit
// SHELL, so fall back to the directory service rather than /bin/sh.
func loginShell() string {
	if sh := os.Getenv("SHELL"); sh != "" {
		return sh
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if out, err := exec.Command("/usr/bin/dscl", ".", "-read", home, "UserShell").Output(); err == nil {
			if sh := parseUserShell(string(out)); sh != "" {
				return sh
			}
		}
	}
	if runtime.GOOS == "darwin" {
		return "/bin/zsh"
	}
	return "/bin/sh"
}

// parseUserShell extracts the path from `dscl . -read <home> UserShell`.
func parseUserShell(out string) string {
	line := strings.TrimSpace(out)
	if i := strings.IndexByte(line, ':'); i >= 0 {
		line = strings.TrimSpace(line[i+1:])
	}
	if strings.HasPrefix(line, "/") {
		return line
	}
	return ""
}

var (
	defaultLocaleOnce sync.Once
	defaultLocaleName string
)

// defaultLocale returns a UTF-8 locale for a GUI launch, which does not inherit
// LANG. The macOS user locale is used when available so the shell's messages
// and character classes match the system.
func defaultLocale() string {
	defaultLocaleOnce.Do(func() {
		if runtime.GOOS != "darwin" {
			defaultLocaleName = "C.UTF-8"
			return
		}
		out, err := exec.Command("/usr/bin/defaults", "read", "-g", "AppleLocale").Output()
		if err != nil {
			defaultLocaleName = "en_US.UTF-8"
			return
		}
		defaultLocaleName = localeFromApple(string(out))
	})
	return defaultLocaleName
}

// localeFromApple converts an AppleLocale value such as "en_US@rg=ruzzzz" to
// the LANG spelling "en_US.UTF-8".
func localeFromApple(raw string) string {
	raw = strings.TrimSpace(raw)
	if i := strings.IndexByte(raw, '@'); i >= 0 {
		raw = raw[:i]
	}
	raw = strings.TrimSuffix(raw, ".UTF-8")
	raw = strings.TrimSuffix(raw, ".UTF8")
	if raw == "" || raw == "C" || raw == "POSIX" {
		return "en_US.UTF-8"
	}
	return strings.ReplaceAll(raw, "-", "_") + ".UTF-8"
}

// isLocaleKey reports whether an environment variable affects the C locale.
func isLocaleKey(key string) bool {
	return key == "LANG" || key == "LANGUAGE" || strings.HasPrefix(key, "LC_")
}
