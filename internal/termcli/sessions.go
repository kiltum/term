package termcli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/policy"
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
	asJSON := fs.Bool("json", false, "print JSON")
	sshHost := fs.String("ssh", "", "list sessions on a remote host over SSH")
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
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	var (
		sessions []protocol.SessionSummary
		metas    []protocol.SessionMeta
		programs []protocol.SessionProgram
		err      error
	)
	if *sshHost != "" {
		sessions, metas, programs, err = listRemoteSessions(remote.Target{
			Host: *sshHost, Port: *sshPort, Term: *remoteTerm, Config: *remoteConfig,
			SSHArgs: sshArgs, Env: sshEnv,
		})
	} else {
		sessions, metas, programs, err = listSessions()
	}
	if err != nil {
		return err
	}
	if *asJSON {
		return writeSessionJSON(os.Stdout, sessions, metas, programs)
	}
	if len(sessions) == 0 {
		fmt.Println("no sessions")
		return nil
	}
	return writeSessionTable(os.Stdout, sessions, metas, programs)
}

// sessionRow is the JSON view of one session.
type sessionRow struct {
	ID          protocol.SessionID `json:"id"`
	Name        string             `json:"name"`
	Title       string             `json:"title,omitempty"`
	CWD         string             `json:"cwd,omitempty"`
	Tabs        uint16             `json:"tabs"`
	Panes       uint16             `json:"panes"`
	Controllers uint16             `json:"controllers"`
	Status      string             `json:"status"`
	// Program fields come from the program-status aggregate when available.
	ProgramState string `json:"program_state,omitempty"`
	ProgramKind  string `json:"program_kind,omitempty"`
	ProgramMsg   string `json:"program_msg,omitempty"`
}

// displayField sanitizes a JSON field for terminal display without shortening
// it to the table width.
func displayField(s string, maxRunes int) string {
	return strings.TrimSpace(policy.SanitizeText(s, maxRunes))
}

func sessionRows(sessions []protocol.SessionSummary, metas []protocol.SessionMeta, programs []protocol.SessionProgram) []sessionRow {
	metaByID := make(map[protocol.SessionID]protocol.SessionMeta, len(metas))
	for _, meta := range metas {
		metaByID[meta.Summary.ID] = meta
	}
	programByID := make(map[protocol.SessionID]protocol.SessionProgram, len(programs))
	for _, prog := range programs {
		programByID[prog.SessionID] = prog
	}
	rows := make([]sessionRow, len(sessions))
	for i, s := range sessions {
		status := "free"
		if s.Controllers > 0 {
			status = "attached"
		}
		meta := metaByID[s.ID]
		prog := programByID[s.ID]
		row := sessionRow{
			ID: s.ID, Name: displayField(s.Name, 64), Title: displayField(meta.Title, 128),
			CWD: displayField(meta.CWD, 256), Tabs: s.Tabs, Panes: s.Panes,
			Controllers: s.Controllers, Status: status,
		}
		if prog.HasState {
			row.ProgramState = prog.State.String()
			row.ProgramKind = displayField(prog.Kind, 32)
			row.ProgramMsg = displayField(prog.Msg, 512)
		}
		rows[i] = row
	}
	return rows
}

func writeSessionJSON(w io.Writer, sessions []protocol.SessionSummary, metas []protocol.SessionMeta, programs []protocol.SessionProgram) error {
	rows := sessionRows(sessions, metas, programs)
	if rows == nil {
		rows = []sessionRow{}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(rows)
}

func writeSessionTable(w io.Writer, sessions []protocol.SessionSummary, metas []protocol.SessionMeta, programs []protocol.SessionProgram) error {
	metaByID := make(map[protocol.SessionID]protocol.SessionMeta, len(metas))
	for _, meta := range metas {
		metaByID[meta.Summary.ID] = meta
	}
	programByID := make(map[protocol.SessionID]protocol.SessionProgram, len(programs))
	for _, prog := range programs {
		programByID[prog.SessionID] = prog
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "ID\tNAME\tTITLE\tCWD\tPROGRAM\tSTATUS")
	for _, s := range sessions {
		status := "free"
		if s.Controllers > 0 {
			status = "attached"
		}
		meta := metaByID[s.ID]
		program := "-"
		if prog := programByID[s.ID]; prog.HasState {
			program = prog.State.String()
			if prog.Kind != "" {
				// Kind comes from terminal output; sanitize it like every other
				// display field so ESC or bidi controls cannot reach the table.
				program += " · " + displayField(prog.Kind, 32)
			}
		}
		_, _ = fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\n",
			s.ID, tableText(s.Name, 24), tableText(meta.Title, 36), tableText(meta.CWD, 40), program, status)
	}
	return tw.Flush()
}

// tableText shortens a display field and keeps an empty value visible as "-".
func tableText(s string, maxRunes int) string {
	return safeText(s, maxRunes)
}

// listRemoteSessions performs a HELLO-only listing over the SSH tunnel.
func listRemoteSessions(target remote.Target) ([]protocol.SessionSummary, []protocol.SessionMeta, []protocol.SessionProgram, error) {
	conn, err := remote.Connect(context.Background(), target, protocol.Hello{
		AttachMode: protocol.AttachObserver,
		Grid:       protocol.GridSize{Cols: 80, Rows: 24},
		CellPx:     protocol.CellSize{W: 8, H: 16},
		ClientName: "term-ls",
		Features:   listFeatures(),
	})
	if err != nil {
		return nil, nil, nil, err
	}
	defer func() { _ = conn.Close() }()
	return listingFrom(conn)
}

// listingFrom reads the handshake summaries and, when the core supports it,
// the richer session metadata. The whole listing is bounded: a core that is
// alive but wedged must not hang the CLI forever.
func listingFrom(conn *client.Conn) ([]protocol.SessionSummary, []protocol.SessionMeta, []protocol.SessionProgram, error) {
	defer conn.SetDeadline(time.Time{})
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	sessions := conn.HelloOK().Sessions
	if sessions == nil {
		sessions = []protocol.SessionSummary{}
	}
	metas, err := fetchSessionMeta(conn)
	if err != nil {
		// Metadata is an enhancement; listings still work without it.
		metas = nil
	}
	programs, err := fetchSessionProgram(conn)
	if err != nil {
		programs = nil
	}
	return sessions, metas, programs, nil
}

// fetchSessionProgram requests the OSC 7501 aggregate listing.
func fetchSessionProgram(conn *client.Conn) ([]protocol.SessionProgram, error) {
	if conn.Supports(protocol.FeatureProgramStatus) == 0 {
		return nil, nil
	}
	if err := conn.Send(&protocol.ListSessionProgram{}); err != nil {
		return nil, err
	}
	for i := 0; i < 8; i++ {
		msg, err := conn.Read()
		if err != nil {
			return nil, err
		}
		switch m := msg.(type) {
		case *protocol.SessionProgramList:
			return m.Sessions, nil
		case *protocol.Error:
			return nil, m
		}
	}
	return nil, errors.New("core did not answer program status")
}

// fetchSessionMeta requests metadata without previews.
func fetchSessionMeta(conn *client.Conn) ([]protocol.SessionMeta, error) {
	if conn.Supports(protocol.FeatureSessionMetadata) == 0 {
		return nil, nil
	}
	if err := conn.Send(&protocol.ListSessionMeta{}); err != nil {
		return nil, err
	}
	for i := 0; i < 8; i++ {
		msg, err := conn.Read()
		if err != nil {
			return nil, err
		}
		switch m := msg.(type) {
		case *protocol.SessionMetaList:
			return m.Sessions, nil
		case *protocol.Error:
			return nil, m
		}
	}
	return nil, errors.New("core did not answer session metadata")
}

// listFeatures lists the optional contracts this CLI understands.
func listFeatures() []protocol.Feature {
	return []protocol.Feature{
		{Name: protocol.FeatureSessionMetadata, Version: 2},
		{Name: protocol.FeatureProgramStatus, Version: 1},
		{Name: protocol.FeatureObserverClient, Version: 1},
		{Name: protocol.FeatureSharedSession, Version: 1},
		{Name: protocol.FeatureFileTransfer, Version: 1},
	}
}

// listSessions performs the HELLO handshake only. It does not attach, so it
// never takes a controller slot or affects a session's size.
func listSessions() ([]protocol.SessionSummary, []protocol.SessionMeta, []protocol.SessionProgram, error) {
	conn, err := dialLocal("term-cli")
	if err != nil {
		if errors.Is(err, errNoCore) {
			return nil, nil, nil, nil
		}
		return nil, nil, nil, err
	}
	defer func() { _ = conn.Close() }()
	return listingFrom(conn)
}

// errNoCore reports that no core socket exists, so there is nothing to list.
var errNoCore = errors.New("termcli: no core")

// dialLocal connects to the per-user core socket. It reports errNoCore when the
// socket is absent, and treats a refused connection like an absent socket.
func dialLocal(clientName string) (*client.Conn, error) {
	path, err := transport.SocketPath()
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, errNoCore
		}
		return nil, err
	}
	conn, err := client.Dial(path, protocol.Hello{
		AttachMode: protocol.AttachController,
		Grid:       protocol.GridSize{Cols: 80, Rows: 24},
		CellPx:     protocol.CellSize{W: 8, H: 16},
		ClientName: clientName,
		Features:   listFeatures(),
	})
	if err != nil {
		var op *net.OpError
		if errors.As(err, &op) {
			// A stale socket or a core that is shutting down leaves nothing
			// to list. The next launch cleans the socket up.
			return nil, errNoCore
		}
		return nil, err
	}
	return conn, nil
}
