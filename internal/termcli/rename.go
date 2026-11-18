package termcli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/policy"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/remote"
)

// RenameUsage writes `term rename` help.
func RenameUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, `Usage: term rename [--ssh host] <session-id> <name>

Give a session a display name. The name appears in "term ls", "term ctl ls",
the session picker and MCP listings. Renaming is metadata only: panes, shells
and terminal state are untouched. The core accepts it from the session's
controller or while the session is free, so an attached UI session must be
renamed by its own window.

Examples:
  term rename 3 auth-refactor
  term rename --ssh me@dev 2 build
`)
}

// Rename implements `term rename`.
func Rename(args []string) error {
	fs := flag.NewFlagSet("rename", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	sshHost := fs.String("ssh", "", "rename a session on a remote host over SSH")
	sshPort := fs.Int("ssh-port", 0, "remote SSH port (0 = ssh config)")
	jump := fs.String("J", "", "ssh ProxyJump host(s), like ssh -J")
	remoteTerm := fs.String("remote-term", "term-headless", "remote headless executable or path")
	remoteConfig := fs.String("remote-config", "", "remote core config path")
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
	if strings.HasPrefix(*sshHost, "-") {
		return fmt.Errorf("--ssh needs the host right after it (got %q); put ssh flags like -J before --ssh, or use --ssh=host", *sshHost)
	}
	rest := fs.Args()
	if len(rest) < 2 {
		return errors.New("usage: term rename [--ssh host] <session-id> <name>")
	}
	id, err := ParseSessionID(rest[0])
	if err != nil {
		return err
	}
	name := strings.TrimSpace(strings.Join(rest[1:], " "))
	if name == "" {
		return errors.New("session name is empty")
	}
	if *sshHost != "" {
		conn, err := remote.Connect(context.Background(), remote.Target{
			Host: *sshHost, Port: *sshPort, Term: *remoteTerm, Config: *remoteConfig,
			SSHArgs: sshArgs, Env: sshEnv,
		}, protocol.Hello{
			AttachMode: protocol.AttachObserver,
			Grid:       protocol.GridSize{Cols: 80, Rows: 24},
			CellPx:     protocol.CellSize{W: 8, H: 16},
			ClientName: "term-rename",
			Features:   listFeatures(),
		})
		if err != nil {
			return err
		}
		defer func() { _ = conn.Close() }()
		return renameOn(conn, id, name)
	}
	conn, err := dialLocal("term-rename")
	if err != nil {
		if errors.Is(err, errNoCore) {
			return errors.New("no live core; start term first")
		}
		return err
	}
	defer func() { _ = conn.Close() }()
	return renameOn(conn, id, name)
}

// renameOn sends the rename and waits for the core's confirmation. The whole
// exchange is deadline-bounded so a wedged core cannot hang the CLI.
func renameOn(conn *client.Conn, id protocol.SessionID, name string) error {
	defer conn.SetDeadline(time.Time{})
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	if conn.Supports(protocol.FeatureSessionMetadata) == 0 {
		return errors.New("this core does not support renaming sessions")
	}
	// The core allows rename only from the session's controller or while the
	// session is free; take the controller slot for the duration of the call.
	if err := conn.Send(&protocol.Attach{
		SessionID: id, Mode: protocol.AttachController,
		Grid:   protocol.GridSize{Cols: 80, Rows: 24},
		CellPx: protocol.CellSize{W: 8, H: 16},
	}); err != nil {
		return err
	}
	attached := false
	for i := 0; i < 4096; i++ {
		msg, err := conn.Read()
		if err != nil {
			return err
		}
		switch m := msg.(type) {
		case *protocol.Attached:
			attached = true
		case *protocol.Error:
			return m
		}
		if attached {
			break
		}
	}
	if !attached {
		return errors.New("core did not answer attach")
	}
	if err := conn.Send(&protocol.RenameSession{SessionID: id, Name: name}); err != nil {
		return err
	}
	for i := 0; i < 4096; i++ {
		msg, err := conn.Read()
		if err != nil {
			return err
		}
		switch m := msg.(type) {
		case *protocol.SessionRenamed:
			if m.SessionID == id {
				fmt.Printf("session %d renamed to %q\n", id, policy.SanitizeText(m.Name, 128))
				return nil
			}
		case *protocol.Error:
			return m
		}
	}
	return errors.New("core did not confirm the rename")
}
