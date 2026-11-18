package termcli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/remote"
	"github.com/kiltum/term/internal/transport"
)

// ParseSessionID accepts the positive decimal id printed by `term ls`.
func ParseSessionID(s string) (protocol.SessionID, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, errors.New("empty session id")
	}
	id, err := strconv.ParseUint(s, 10, 64)
	if err != nil || id == 0 {
		return 0, fmt.Errorf("invalid session id %q (use an id from `term ls`)", s)
	}
	return protocol.SessionID(id), nil
}

// List prints the sessions a UI can attach to. It never starts a core: a
// missing or unreachable socket simply means no sessions are running.
func List(args []string) error {
	fs := flag.NewFlagSet("ls", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	sshHost := fs.String("ssh", "", "list sessions on a remote host over SSH")
	sshPort := fs.Int("ssh-port", 0, "remote SSH port (0 = ssh config)")
	remoteTerm := fs.String("remote-term", "term-headless", "remote headless executable or path")
	remoteConfig := fs.String("remote-config", "", "remote core config path")
	var sshArgs stringListFlag
	var sshEnv envFlags
	fs.Var(&sshArgs, "ssh-arg", "extra ssh argument (repeatable)")
	fs.Var(&sshEnv, "ssh-env", "remote environment KEY=VALUE (repeatable)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	var (
		sessions []protocol.SessionSummary
		err      error
	)
	if *sshHost != "" {
		sessions, err = listRemoteSessions(remote.Target{
			Host: *sshHost, Port: *sshPort, Term: *remoteTerm, Config: *remoteConfig,
			SSHArgs: sshArgs, Env: sshEnv,
		})
	} else {
		sessions, err = listSessions()
	}
	if err != nil {
		return err
	}
	if len(sessions) == 0 {
		fmt.Println("no sessions")
		return nil
	}
	return writeSessionTable(os.Stdout, sessions)
}

func writeSessionTable(w io.Writer, sessions []protocol.SessionSummary) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "ID\tTABS\tPANES\tSTATUS")
	for _, s := range sessions {
		status := "free"
		if s.Controllers > 0 {
			status = "attached"
		}
		_, _ = fmt.Fprintf(tw, "%d\t%d\t%d\t%s\n", s.ID, s.Tabs, s.Panes, status)
	}
	return tw.Flush()
}

// listRemoteSessions performs a HELLO-only listing over the SSH tunnel.
func listRemoteSessions(target remote.Target) ([]protocol.SessionSummary, error) {
	conn, err := remote.Connect(context.Background(), target, protocol.Hello{
		AttachMode: protocol.AttachObserver,
		Grid:       protocol.GridSize{Cols: 80, Rows: 24},
		CellPx:     protocol.CellSize{W: 8, H: 16},
		ClientName: "term-ls",
	})
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	sessions := conn.HelloOK().Sessions
	if sessions == nil {
		sessions = []protocol.SessionSummary{}
	}
	return sessions, nil
}

// listSessions performs the HELLO handshake only. It does not attach, so it
// never takes a controller slot or affects a session's size.
func listSessions() ([]protocol.SessionSummary, error) {
	path, err := transport.SocketPath()
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	conn, err := client.Dial(path, protocol.Hello{
		AttachMode: protocol.AttachController,
		Grid:       protocol.GridSize{Cols: 80, Rows: 24},
		CellPx:     protocol.CellSize{W: 8, H: 16},
		ClientName: "term-cli",
	})
	if err != nil {
		var op *net.OpError
		if errors.As(err, &op) {
			// A stale socket or a core that is shutting down leaves nothing
			// to list. The next launch cleans the socket up.
			return nil, nil
		}
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	return conn.HelloOK().Sessions, nil
}
