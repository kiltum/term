package termcli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/kiltum/term/internal/control"
	"github.com/kiltum/term/internal/launch"
	"github.com/kiltum/term/internal/protocol"
)

// Ctl implements `term ctl`: a headless control CLI over the local core.
func Ctl(args []string) error {
	if len(args) == 0 {
		CtlUsage(os.Stdout)
		return nil
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "help", "-h", "--help":
		CtlUsage(os.Stdout)
		return nil
	case "ls", "list":
		return ctlList(rest)
	case "new":
		return ctlNew(rest)
	case "panes":
		return ctlPanes(rest)
	case "send":
		return ctlSend(rest)
	case "keys":
		return ctlKeys(rest)
	case "capture", "cap":
		return ctlCapture(rest)
	case "wait":
		return ctlWait(rest)
	case "resize":
		return ctlResize(rest)
	case "close":
		return ctlClose(rest)
	default:
		return fmt.Errorf("unknown ctl command %q (run \"term ctl help\")", cmd)
	}
}

func ctlManager() *control.Manager { return control.NewManager("") }

func ctlList(args []string) error {
	fs := flag.NewFlagSet("ctl ls", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	if _, err := parseCtlArgs(fs, args); err != nil {
		return err
	}
	sessions, err := ctlManager().List(context.Background())
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(os.Stdout).Encode(sessions)
	}
	if len(sessions) == 0 {
		fmt.Println("no sessions")
		return nil
	}
	return writeSessionTable(os.Stdout, sessions, nil, nil)
}

func ctlNew(args []string) error {
	fs := flag.NewFlagSet("ctl new", flag.ContinueOnError)
	name := fs.String("name", "", "session display name")
	cwd := fs.String("cwd", "", "initial working directory")
	shell := fs.String("shell", "", "shell command to run instead of the configured shell")
	cols := fs.Int("cols", 80, "columns")
	rows := fs.Int("rows", 24, "rows")
	scrollback := fs.Uint("scrollback", 0, "retained scrollback lines (0 = core default)")
	configPath := fs.String("config", "", "core config when starting a new core")
	var env envFlags
	fs.Var(&env, "env", "extra KEY=VALUE (repeatable; merged into the environment)")
	pos, err := parseCtlArgs(fs, args)
	if err != nil {
		return err
	}
	argv := pos
	var req control.CreateRequest
	if *cols < 1 || *cols > protocol.MaxGridCols || *rows < 1 || *rows > protocol.MaxGridRows {
		return fmt.Errorf("ctl new: cols/rows out of range")
	}
	if *scrollback > math.MaxUint32 {
		return fmt.Errorf("ctl new: scrollback out of range")
	}
	req.Name = *name
	req.Dir = *cwd
	req.Scrollback = uint32(*scrollback)
	req.Grid = protocol.GridSize{Cols: uint16(*cols), Rows: uint16(*rows)}
	req.CellPx = protocol.CellSize{W: 8, H: 16}
	switch {
	case *shell != "" && len(argv) > 0:
		return errors.New("ctl new: use either -shell or a command argv, not both")
	case *shell != "":
		req.Command = *shell
	case len(argv) > 0:
		req.Command = argv[0]
		req.Args = argv[1:]
	}
	if len(env) > 0 {
		base := os.Environ()
		base = append(base, env...)
		req.Env = base
	}
	// A new session needs a core. Starting the per-user core is fine: the
	// session outlives this CLI process.
	corePath, err := launch.EnsureCore(*configPath)
	if err != nil {
		return err
	}
	m := control.NewManager(corePath)
	sess, err := m.Create(context.Background(), req)
	if err != nil {
		return err
	}
	panes := sess.Panes()
	paneID := protocol.PaneID(0)
	if len(panes) > 0 {
		paneID = panes[0].ID
	}
	fmt.Printf("session %d pane %d\n", sess.ID(), paneID)
	return sess.Close()
}

type envFlags []string

func (e *envFlags) String() string { return strings.Join(*e, ",") }
func (e *envFlags) Set(v string) error {
	if !strings.Contains(v, "=") {
		return fmt.Errorf("env %q is not KEY=VALUE", v)
	}
	*e = append(*e, v)
	return nil
}

func ctlPanes(args []string) error {
	fs := flag.NewFlagSet("ctl panes", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	pos, err := parseCtlArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: term ctl panes <session-id>")
	}
	sid, err := ParseSessionID(pos[0])
	if err != nil {
		return err
	}
	sess, err := attachControl(sid, true)
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close() }()
	panes := sess.Panes()
	if *asJSON {
		return json.NewEncoder(os.Stdout).Encode(panes)
	}
	for _, p := range panes {
		state := "running"
		if !p.Alive {
			state = "exited"
		}
		fmt.Printf("pane %d  %dx%d  %s  %s\n", p.ID, p.Cols, p.Rows, state, safeText(p.Title, 200))
	}
	return nil
}

func ctlSend(args []string) error {
	fs := flag.NewFlagSet("ctl send", flag.ContinueOnError)
	enter := fs.Bool("enter", false, "press Return after the text")
	pos, err := parseCtlArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 3 {
		return errors.New("usage: term ctl send <session-id> <pane-id> <text> [more text]")
	}
	sid, err := ParseSessionID(pos[0])
	if err != nil {
		return err
	}
	pid, err := parsePaneID(pos[1])
	if err != nil {
		return err
	}
	text := strings.Join(pos[2:], " ")
	sess, err := attachControl(sid, false)
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close() }()
	if err := sess.SendText(pid, text, *enter); err != nil {
		return err
	}
	return nil
}

func ctlKeys(args []string) error {
	if len(args) < 3 {
		return errors.New("usage: term ctl keys <session-id> <pane-id> <key> [more keys]")
	}
	sid, err := ParseSessionID(args[0])
	if err != nil {
		return err
	}
	pid, err := parsePaneID(args[1])
	if err != nil {
		return err
	}
	sess, err := attachControl(sid, false)
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close() }()
	return sess.SendKeys(pid, args[2:])
}

func ctlCapture(args []string) error {
	fs := flag.NewFlagSet("ctl capture", flag.ContinueOnError)
	scrollback := fs.Int("scrollback", 0, "include this many rows above the visible screen")
	join := fs.Bool("join-wrapped", false, "join soft-wrapped rows")
	asJSON := fs.Bool("json", false, "print metadata and text as JSON")
	raw := fs.Bool("raw", false, "print captured text without sanitizing terminal controls")
	pos, err := parseCtlArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return errors.New("usage: term ctl capture <session-id> <pane-id>")
	}
	sid, err := ParseSessionID(pos[0])
	if err != nil {
		return err
	}
	pid, err := parsePaneID(pos[1])
	if err != nil {
		return err
	}
	sess, err := attachControl(sid, true)
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close() }()
	snap, err := sess.Capture(context.Background(), pid, control.CaptureOptions{
		Scrollback:  *scrollback,
		JoinWrapped: *join,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(os.Stdout).Encode(snap)
	}
	text := snap.Text
	if !*raw {
		text = captureText(text)
	}
	fmt.Print(text)
	if !strings.HasSuffix(text, "\n") {
		fmt.Println()
	}
	return nil
}

func ctlWait(args []string) error {
	fs := flag.NewFlagSet("ctl wait", flag.ContinueOnError)
	match := fs.String("match", "", "wait until the visible text contains this")
	regex := fs.Bool("regex", false, "treat -match as a regular expression")
	quiet := fs.Duration("quiet", 0, "wait until output is quiet for this long (default 500ms when no match)")
	timeout := fs.Duration("timeout", 30*time.Second, "overall timeout")
	asJSON := fs.Bool("json", false, "print JSON")
	raw := fs.Bool("raw", false, "print captured text without sanitizing terminal controls")
	pos, err := parseCtlArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return errors.New("usage: term ctl wait <session-id> <pane-id>")
	}
	sid, err := ParseSessionID(pos[0])
	if err != nil {
		return err
	}
	pid, err := parsePaneID(pos[1])
	if err != nil {
		return err
	}
	sess, err := attachControl(sid, true)
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close() }()
	quietFor := *quiet
	if *match == "" && quietFor == 0 {
		quietFor = 500 * time.Millisecond
	}
	res, err := sess.Wait(context.Background(), pid, control.WaitOptions{
		Match: *match, Regex: *regex, Quiet: quietFor, Timeout: *timeout,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(os.Stdout).Encode(res)
	}
	text := res.Capture.Text
	if !*raw {
		text = captureText(text)
	}
	fmt.Print(text)
	if !strings.HasSuffix(text, "\n") {
		fmt.Println()
	}
	if !res.Matched && !res.Quiet {
		return errors.New("wait timed out")
	}
	return nil
}

func ctlResize(args []string) error {
	if len(args) != 4 {
		return errors.New("usage: term ctl resize <session-id> <pane-id> <cols> <rows>")
	}
	sid, err := ParseSessionID(args[0])
	if err != nil {
		return err
	}
	pid, err := parsePaneID(args[1])
	if err != nil {
		return err
	}
	cols, err := strconv.Atoi(args[2])
	if err != nil {
		return fmt.Errorf("columns: %w", err)
	}
	rows, err := strconv.Atoi(args[3])
	if err != nil {
		return fmt.Errorf("rows: %w", err)
	}
	sess, err := attachControlMode(sid, protocol.AttachInteractive)
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close() }()
	return sess.Resize(pid, cols, rows, protocol.CellSize{W: 8, H: 16})
}

func ctlClose(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: term ctl close <session-id>")
	}
	sid, err := ParseSessionID(args[0])
	if err != nil {
		return err
	}
	sess, err := attachControlMode(sid, protocol.AttachInteractive)
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close() }()
	if err := sess.CloseSession(); err != nil {
		return err
	}
	return sess.WaitClosedErr(context.Background(), 2*time.Second)
}

// attachControl joins a session through a fresh connection. Observer attaches
// are read-only; input attaches may type but not resize. Cores without shared
// sessions fall back to the controller role.
func attachControl(sid protocol.SessionID, observer bool) (*control.Session, error) {
	mode := protocol.AttachInput
	if observer {
		mode = protocol.AttachObserver
	}
	return attachControlMode(sid, mode)
}

func attachControlMode(sid protocol.SessionID, mode protocol.AttachMode) (*control.Session, error) {
	m := ctlManager()
	return m.AttachMode(context.Background(), sid, mode)
}

func parsePaneID(s string) (protocol.PaneID, error) {
	id, err := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
	if err != nil || id == 0 {
		return 0, fmt.Errorf("invalid pane id %q", s)
	}
	return protocol.PaneID(id), nil
}

// parseCtlArgs parses flags and positionals in any order. The standard flag
// package stops at the first positional, but ctl commands read best as
// "ctl send --enter 1 4 echo hi".
func parseCtlArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	defs := make(map[string]*flag.Flag)
	fs.VisitAll(func(f *flag.Flag) { defs[f.Name] = f })
	var flagArgs, pos []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			pos = append(pos, arg)
			continue
		}
		name := strings.TrimLeft(arg, "-")
		if j := strings.IndexByte(name, '='); j >= 0 {
			flagArgs = append(flagArgs, arg)
			continue
		}
		f, ok := defs[name]
		if !ok {
			flagArgs = append(flagArgs, arg)
			continue
		}
		flagArgs = append(flagArgs, arg)
		if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bf.IsBoolFlag() {
			continue
		}
		if i+1 < len(args) {
			i++
			flagArgs = append(flagArgs, args[i])
		}
	}
	if err := fs.Parse(flagArgs); err != nil {
		return nil, err
	}
	return pos, nil
}
