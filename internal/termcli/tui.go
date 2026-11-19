package termcli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/tui"
)

// TUIUsage writes `term tui` help.
func TUIUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, `Usage: term tui [-config path] [session-id]

Attach to a session with the text-mode client, drawn with ANSI escapes in the
current terminal. Use it where the graphical client cannot run: servers over
SSH, serial or air-gapped paths, terminals without a GPU, low-memory machines.
It renders the live screen of the session's active pane; inline images,
mouse selection and scrollback browsing are not available. Ctrl+Q detaches
without touching the session.

`)
}

// TUI implements `term tui`.
func TUI(args []string) error {
	fs := flag.NewFlagSet("tui", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "", "core config file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var sid protocol.SessionID
	if fs.NArg() > 0 {
		id, err := ParseSessionID(fs.Arg(0))
		if err != nil {
			return err
		}
		sid = id
	}
	if fs.NArg() > 1 {
		return errors.New("usage: term tui [-config path] [session-id]")
	}
	return tui.Run(tui.Options{SessionID: sid, ConfigPath: *configPath})
}
