// Package corecmd implements the hidden headless core role of the launcher.
// It is pure Go: no Gio, cgo or presentation code, so the same core can run on
// a remote Linux host through term-headless.
package corecmd

import (
	"errors"
	"flag"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/kiltum/term/internal/config"
	"github.com/kiltum/term/internal/core"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/server"
	"github.com/kiltum/term/internal/state"
	"github.com/kiltum/term/internal/version"
)

// Run serves the per-user core until it has no sessions or receives a signal.
// It loads only session/worker configuration; presentation config belongs to
// each UI client.
func Run(args []string) error {
	fs := flag.NewFlagSet("__core", flag.ContinueOnError)
	configPath := fs.String("config", "", "config file")
	theme := fs.String("theme", "", "presentation theme override")
	execCmd := fs.String("exec", "", "run this command instead of the configured shell")
	if err := fs.Parse(args); err != nil {
		return err
	}
	opts, perUser, err := coreOptions(*configPath, *theme, *execCmd, fs.Args())
	if err != nil {
		return err
	}
	s, err := server.Start(opts)
	if err != nil {
		return err
	}
	if perUser {
		go watchSessionConfig(*configPath, *theme, s)
	}
	return serve(s, perUser)
}

// Takeover adopts a live core's sessions into this process. The launcher starts
// it when the binary on disk is newer than the running core (ADR 0020).
func Takeover(args []string) error {
	fs := flag.NewFlagSet("__takeover", flag.ContinueOnError)
	configPath := fs.String("config", "", "config file")
	theme := fs.String("theme", "", "presentation theme override")
	execCmd := fs.String("exec", "", "run this command instead of the configured shell")
	socket := fs.String("socket", "", "core socket to take over")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *socket == "" {
		return errors.New("corecmd: takeover needs -socket")
	}
	opts, perUser, err := coreOptions(*configPath, *theme, *execCmd, fs.Args())
	if err != nil {
		return err
	}
	s, err := server.Takeover(*socket, opts)
	if err != nil {
		return err
	}
	if perUser {
		go watchSessionConfig(*configPath, *theme, s)
	}
	return serve(s, perUser)
}

// coreOptions resolves the session/worker settings shared by a fresh core and
// a takeover. The bool reports whether this is the per-user core (which saves
// the last working directory).
func coreOptions(configPath, theme, execCmd string, args []string) (server.Options, bool, error) {
	cfg, err := config.LoadWithTheme(configPath, theme)
	if err != nil {
		return server.Options{}, false, err
	}
	sess := cfg.SessionSettings()
	prog, progArgs := shellCommand(execCmd, args, sess.Shell)
	opts := server.Options{
		CoreVersion: version.BuildIdentity(),
		Session: protocol.WorkerSessionConfig{
			Name:       prog,
			Args:       progArgs,
			Env:        mergedEnv(sess.Env),
			Dir:        sess.Shell.WorkingDirectory,
			Scrollback: uint32(sess.Scrollback),
		},
		// Resolve the directory per session so a running core still seeds new
		// sessions from the last directory saved by a previous one.
		DefaultDir: func() string {
			return startupWorkingDir(sess.Shell.WorkingDirectory, lastWorkingDirectory())
		},
		NewWorker: server.NewProcessWorker,
	}
	// `-e` is a private run-to-completion core; it must not overwrite the
	// user's remembered session directory.
	perUser := execCmd == ""
	if perUser {
		opts.OnSessionDir = saveDirectory
	}
	return opts, perUser, nil
}

// watchSessionConfig re-reads the config file and applies the session/worker
// part to the running core. Presentation settings are the client's business;
// shell, environment and cwd apply to new panes, scrollback to live workers.
func watchSessionConfig(configPath, theme string, s *server.Server) {
	if config.ResolvePath(configPath) == "" {
		return
	}
	watcher := config.NewPathWatcher(configPath)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.Done():
			return
		case <-ticker.C:
		}
		changed, err := watcher.Poll()
		if err != nil {
			slog.Debug("watch session config", "err", err)
			continue
		}
		if !changed {
			continue
		}
		cfg, err := config.LoadWithTheme(configPath, theme)
		if err != nil {
			slog.Warn("reload session config", "err", err)
			continue
		}
		if !cfg.Reload.Watch {
			continue
		}
		s.UpdateSessionConfig(workerConfigFromConfig(cfg))
		slog.Info("core: session config reloaded")
	}
}

// workerConfigFromConfig is the session/worker part of a parsed config.
func workerConfigFromConfig(cfg config.Config) protocol.WorkerSessionConfig {
	sess := cfg.SessionSettings()
	prog, progArgs := shellCommand("", nil, sess.Shell)
	return protocol.WorkerSessionConfig{
		Name:       prog,
		Args:       progArgs,
		Env:        mergedEnv(sess.Env),
		Dir:        sess.Shell.WorkingDirectory,
		Scrollback: uint32(sess.Scrollback),
	}
}

// serve waits for the core to exit and persists the last directory for the
// per-user core.
func serve(s *server.Server, perUser bool) error {
	defer func() { _ = s.Close() }()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(signals)
	select {
	case <-s.Done():
		if perUser {
			saveDirectory(latestSessionDir(s.Workspace()))
		}
		return nil
	case <-signals:
		if perUser {
			saveDirectory(latestSessionDir(s.Workspace()))
		}
		return s.Close()
	}
}

// saveDirectory persists the last working directory, ignoring an empty value.
func saveDirectory(dir string) {
	if dir == "" {
		return
	}
	path := state.DefaultPath()
	if path == "" {
		return
	}
	if err := state.Save(path, state.State{LastDirectory: dir}); err != nil {
		slog.Debug("state save", "err", err)
	}
}

// latestSessionDir returns the active directory of the newest session that
// reported one.
func latestSessionDir(ws *core.Workspace) string {
	infos := ws.Sessions()
	for i := len(infos) - 1; i >= 0; i-- {
		if infos[i].CWD != "" {
			return infos[i].CWD
		}
	}
	return ""
}

// shellCommand resolves the process to start. -e has two compatible forms:
//
//	term -e 'shell command'   runs the value through /bin/sh -c
//	term -e vim file          runs vim with the remaining arguments as argv
func shellCommand(execCmd string, execArgs []string, cfg config.Shell) (string, []string) {
	if execCmd != "" {
		if len(execArgs) > 0 {
			return execCmd, append([]string(nil), execArgs...)
		}
		return "/bin/sh", []string{"-c", execCmd}
	}
	prog := cfg.Program
	if prog == "" {
		prog = loginShell()
		if len(cfg.Args) == 0 {
			return prog, []string{"-l"}
		}
	}
	return prog, append([]string(nil), cfg.Args...)
}

// startupWorkingDir returns the directory a new session starts in.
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
// LANG.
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

func isLocaleKey(key string) bool {
	return key == "LANG" || key == "LANGUAGE" || strings.HasPrefix(key, "LC_")
}

// mergedEnv overlays config values on the current environment.
func mergedEnv(extra map[string]string) []string {
	values := make(map[string]string, len(extra)+32)
	for _, entry := range os.Environ() {
		if i := strings.IndexByte(entry, '='); i > 0 {
			values[entry[:i]] = entry[i+1:]
		}
	}
	for k, v := range extra {
		values[k] = v
	}
	for k, v := range values {
		if v == "" && isLocaleKey(k) {
			delete(values, k)
		}
	}
	if values["LC_ALL"] == "" && values["LANG"] == "" && values["LC_CTYPE"] == "" {
		values["LANG"] = defaultLocale()
	}
	out := make([]string, 0, len(values))
	for k, v := range values {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

// lastWorkingDirectory returns the persisted working directory used to seed a
// new session. A missing or malformed state file is ignored.
func lastWorkingDirectory() string {
	path := state.DefaultPath()
	if path == "" {
		return ""
	}
	st, err := state.Load(path)
	if err != nil {
		slog.Debug("state load", "err", err)
		return ""
	}
	return st.LastDirectory
}
