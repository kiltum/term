// Package launch finds or starts the per-user core process and returns the
// socket a UI client should dial. It is the only place that daemonizes the
// core; clients and workers never spawn another core.
package launch

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/transport"
	"github.com/kiltum/term/internal/version"
)

// EnsureCore returns the core socket path, starting a detached __core process
// when no live core is listening. configPath may be empty for the default
// config.
func EnsureCore(configPath string) (string, error) {
	return EnsureCoreWithTheme(configPath, "")
}

// EnsureCoreWithTheme is EnsureCore with the client's -theme override, so a
// core does not reject a config whose theme file is replaced by that flag.
func EnsureCoreWithTheme(configPath, theme string) (string, error) {
	path, _, err := ensureCore(configPath, theme, nil, false)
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
	return EnsureCoreCommandWithTheme(configPath, "", command, args)
}

// EnsureCoreCommandWithTheme is EnsureCoreCommand with a -theme override.
func EnsureCoreCommandWithTheme(configPath, theme, command string, args []string) (string, func(), error) {
	extra := []string{"-exec", command}
	if len(args) > 0 {
		extra = append(extra, "--")
		extra = append(extra, args...)
	}
	return ensureCore(configPath, theme, extra, true)
}

func ensureCore(configPath, theme string, extraArgs []string, owned bool) (string, func(), error) {
	path, err := transport.SocketPath()
	if err != nil {
		return "", func() {}, err
	}
	if !owned && coreAlive(path) {
		maybeUpgradeCore(path, configPath, theme)
		if coreAlive(path) {
			return path, func() {}, nil
		}
		// The old core exited during a failed upgrade; start a fresh one.
	}
	exe, err := os.Executable()
	if err != nil {
		return "", func() {}, fmt.Errorf("launch: executable: %w", err)
	}
	args := []string{"__core"}
	if configPath != "" {
		args = append(args, "-config", configPath)
	}
	if theme != "" {
		args = append(args, "-theme", theme)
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
	msg := "launch: core did not become ready"
	if tail := coreLogTail(); tail != "" {
		msg += ": " + tail
	}
	return "", func() {}, errors.New(msg)
}

// coreLogTail returns the last non-empty line of the core log, if any. A
// launcher timeout is otherwise blind: the child's own error (config parse,
// lock in use) is written there.
func coreLogTail() string {
	path := CoreLogPath()
	if path == "" {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return ""
	}
	const maxTail = 4096
	off := info.Size() - maxTail
	if off < 0 {
		off = 0
	}
	buf := make([]byte, info.Size()-off)
	if _, err := f.ReadAt(buf, off); err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(buf)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return line
		}
	}
	return ""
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

// maybeUpgradeCore replaces a running core with this binary through the
// graceful handoff. The trigger is the core's build identity (not only the
// protocol minor): patch releases keep the same wire minor, but still need to
// migrate long-lived sessions so old binaries and workers do not linger. It is
// best-effort: on any failure the running core stays and clients use its older
// protocol baseline.
func maybeUpgradeCore(path, configPath, theme string) {
	ok, err := coreHello(path)
	if err != nil {
		return
	}
	if !coreNeedsUpgrade(ok) {
		return
	}
	if !advertises(ok.Features, protocol.FeatureCoreHandoff) {
		slog.Warn("term: running core is older and predates handoff; restart it when its sessions end",
			"core", ok.CoreVersion, "minor", ok.Minor)
		return
	}
	exe, err := os.Executable()
	if err != nil {
		slog.Warn("term: locate executable for core upgrade", "err", err)
		return
	}
	args := []string{"__takeover", "--socket", path}
	if configPath != "" {
		args = append(args, "-config", configPath)
	}
	if theme != "" {
		args = append(args, "-theme", theme)
	}
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	out := openCoreLog()
	if out != nil {
		defer func() { _ = out.Close() }()
		cmd.Stdout = out
		cmd.Stderr = out
	}
	if err := cmd.Start(); err != nil {
		slog.Warn("term: start core takeover", "err", err)
		return
	}
	_ = cmd.Process.Release()

	target := version.BuildIdentity()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if next, err := coreHello(path); err == nil && next.CoreVersion == target {
			slog.Info("term: core upgraded", "from", ok.CoreVersion, "to", next.CoreVersion)
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	slog.Warn("term: core upgrade did not finish; continuing on the running core", "core", ok.CoreVersion)
}

// coreNeedsUpgrade reports whether the running core should hand off to this
// binary. A newer protocol minor always wins; otherwise release versions are
// compared numerically so patch updates take over without downgrading a newer
// core. Same-version legacy cores (without a build suffix) are replaced once
// by a stamped build; two stamped builds of the same release are not swapped
// back and forth.
func coreNeedsUpgrade(ok *protocol.HelloOK) bool {
	if ok == nil || ok.CoreVersion == version.BuildIdentity() {
		return false
	}
	if ok.Minor < protocol.MinorVersion {
		return true
	}
	if ok.Minor > protocol.MinorVersion {
		return false
	}
	cur := version.Terminal()
	coreBase, coreHasBuild := splitBuildIdentity(ok.CoreVersion)
	if cmp, parsed := version.CompareRelease(cur, coreBase); parsed {
		if cmp != 0 {
			return cmp > 0
		}
		return !coreHasBuild && version.Commit != ""
	}
	return true
}

// splitBuildIdentity strips the build metadata after '+' and reports whether
// it was present.
func splitBuildIdentity(s string) (base string, hasBuild bool) {
	if i := strings.IndexByte(s, '+'); i >= 0 {
		return s[:i], true
	}
	return s, false
}

// coreHello performs the protocol handshake without attaching to a session.
func coreHello(path string) (*protocol.HelloOK, error) {
	c, err := client.Dial(path, protocol.Hello{
		ClientName: "term-launch",
		AttachMode: protocol.AttachObserver,
		Grid:       protocol.GridSize{Cols: 1, Rows: 1},
		CellPx:     protocol.CellSize{W: 1, H: 1},
	})
	if err != nil {
		return nil, err
	}
	ok := c.HelloOK()
	_ = c.Close()
	return &ok, nil
}

func advertises(features []protocol.Feature, name string) bool {
	for _, f := range features {
		if f.Name == name {
			return true
		}
	}
	return false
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
