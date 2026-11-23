package termcli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/control"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/remote"
)

// Cp copies one file between this machine and a session host over the same
// SSH target as attach (ADR 0022). One argument side is written ":path" for
// the session host; a bare ":" uses the session working directory and the
// local basename.
func Cp(args []string) error {
	fs := flag.NewFlagSet("cp", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	sshHost := fs.String("ssh", "", "session host over SSH")
	sshPort := fs.Int("ssh-port", 0, "remote SSH port (0 = ssh config)")
	jump := fs.String("J", "", "ssh ProxyJump host(s), like ssh -J")
	remoteTerm := fs.String("remote-term", "term-headless", "remote headless executable or path")
	remoteConfig := fs.String("remote-config", "", "remote core config path")
	sessionID := fs.Uint64("session", 0, "session id (from term ls); optional when one session exists")
	var sshArgs stringListFlag
	var sshEnv envFlags
	fs.Var(&sshArgs, "ssh-arg", "extra ssh argument (repeatable)")
	fs.Var(&sshEnv, "ssh-env", "remote environment KEY=VALUE (repeatable)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *jump != "" {
		sshArgs = append([]string{"-J", *jump}, sshArgs...)
	}
	if fs.NArg() != 2 {
		return errors.New("usage: term cp [--ssh host] SRC :DST   or   SRC=:remote DST=local")
	}
	src, dst := fs.Arg(0), fs.Arg(1)
	direction := ""
	switch {
	case strings.HasPrefix(src, ":"):
		direction = "download"
	case strings.HasPrefix(dst, ":"):
		direction = "upload"
	default:
		return errors.New("one side must be :path (the session host)")
	}

	target := remote.Target{
		Host: *sshHost, Port: *sshPort, Term: *remoteTerm, Config: *remoteConfig,
		SSHArgs: sshArgs, Env: sshEnv,
	}
	sid, err := cpSession(*sshHost, target, protocol.SessionID(*sessionID))
	if err != nil {
		return err
	}

	conn, err := cpConnect(target, *sshHost)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if err := control.AttachTransfer(conn, sid); err != nil {
		return err
	}

	if direction == "upload" {
		remotePath := strings.TrimPrefix(dst, ":")
		if remotePath == "" || strings.HasSuffix(remotePath, "/") {
			remotePath = path.Join(remotePath, filepath.Base(src))
		}
		if _, err := os.Stat(src); err != nil {
			return fmt.Errorf("cp: %w", err)
		}
		n, err := control.Upload(conn, sid, src, remotePath)
		if err != nil {
			return err
		}
		fmt.Printf("uploaded %d bytes to :%s\n", n, remotePath)
		return nil
	}

	remotePath := strings.TrimPrefix(src, ":")
	if remotePath == "" {
		return errors.New("cp: remote source path is empty")
	}
	local := dst
	if info, err := os.Stat(local); err == nil && info.IsDir() {
		local = filepath.Join(local, path.Base(remotePath))
	}
	n, err := control.Download(conn, sid, remotePath, local)
	if err != nil {
		return err
	}
	fmt.Printf("downloaded %d bytes to %s\n", n, local)
	return nil
}

// cpSession resolves the target session: an explicit id, or the only session.
func cpSession(sshHost string, target remote.Target, want protocol.SessionID) (protocol.SessionID, error) {
	if want != 0 {
		return want, nil
	}
	var sessions []protocol.SessionSummary
	var err error
	if sshHost != "" {
		sessions, _, _, err = listRemoteSessions(target)
	} else {
		sessions, _, _, err = listSessions()
	}
	if err != nil {
		return 0, err
	}
	switch len(sessions) {
	case 0:
		return 0, errors.New("cp: no live sessions")
	case 1:
		return sessions[0].ID, nil
	default:
		ids := make([]string, 0, len(sessions))
		for _, s := range sessions {
			ids = append(ids, fmt.Sprintf("%d", s.ID))
		}
		return 0, fmt.Errorf("cp: several sessions (%s); choose one with --session", strings.Join(ids, ", "))
	}
}

func cpConnect(target remote.Target, sshHost string) (*client.Conn, error) {
	if sshHost != "" {
		return remote.Connect(context.Background(), target, protocol.Hello{
			AttachMode: protocol.AttachObserver,
			Grid:       protocol.GridSize{Cols: 80, Rows: 24},
			CellPx:     protocol.CellSize{W: 8, H: 16},
			ClientName: "term-cp",
			Features:   listFeatures(),
		})
	}
	conn, err := dialLocal("term-cp")
	if errors.Is(err, errNoCore) {
		return nil, errors.New("cp: no live core")
	}
	return conn, err
}
