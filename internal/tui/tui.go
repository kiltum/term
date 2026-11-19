package tui

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/input"
	"github.com/kiltum/term/internal/launch"
	"github.com/kiltum/term/internal/policy"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/vt"
)

// Options configures one TUI client run.
type Options struct {
	// SessionID selects a session; zero attaches to the newest free session
	// or creates one when every session is controlled.
	SessionID protocol.SessionID
	// Connect opens the core connection. Nil dials the local per-user core,
	// starting it when needed; a remote attach supplies an SSH-backed stream.
	Connect func(protocol.Hello) (*client.Conn, error)
	// ConfigPath is the core config file for the local transport; empty uses
	// the default.
	ConfigPath string
	// In and Out default to stdin and stdout.
	In, Out *os.File
}

const flushDelay = 25 * time.Millisecond

// Run attaches to a session and serves it in the terminal until detach
// (Ctrl+Q), session end or a fatal error.
func Run(opts Options) error {
	in, out := opts.In, opts.Out
	if in == nil {
		in = os.Stdin
	}
	if out == nil {
		out = os.Stdout
	}
	if !isTerminal(in) {
		return errors.New("tui: stdin is not a terminal")
	}
	restoreTerm, err := enterRaw(in)
	if err != nil {
		return err
	}
	defer restoreTerm()

	cols, rows := termSize(out)
	connectFn := opts.Connect
	if connectFn == nil {
		path, err := launch.EnsureCore(opts.ConfigPath)
		if err != nil {
			return err
		}
		connectFn = func(hello protocol.Hello) (*client.Conn, error) {
			return client.Dial(path, hello)
		}
	}
	conn, err := connectFn(protocol.Hello{
		AttachMode: protocol.AttachController,
		Grid:       protocol.GridSize{Cols: uint16(cols), Rows: uint16(rows)},
		CellPx:     protocol.CellSize{W: 8, H: 16},
		ClientName: "term-tui",
	})
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	attached, pending, err := attach(conn, opts.SessionID, cols, rows)
	if err != nil {
		return err
	}
	pane := activePane(attached)
	if pane == 0 {
		return errors.New("tui: session has no pane")
	}

	// The UI proper starts here; keep errors above on a clean terminal.
	_, _ = fmt.Fprint(out, "\x1b[?1049h\x1b[?2004h\x1b[?25l")
	defer func() { _, _ = fmt.Fprint(out, "\x1b[0m\x1b[?25h\x1b[?2004l\x1b[?1049l") }()

	st := &state{conn: conn, pane: pane, mirror: client.NewMirror(cols, rows), dirty: true}
	for _, msg := range pending {
		st.apply(msg)
	}
	sendSize(conn, pane, cols, rows)

	var wg sync.WaitGroup
	done := make(chan struct{})
	items := make(chan []item, 8)
	quit := make(chan error, 1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := readConn(st, quit); err != nil {
			select {
			case quit <- err:
			case <-done:
			}
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		readInput(in, items, quit, done)
	}()

	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	defer signal.Stop(winch)
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(interrupt)

	tick := time.NewTicker(16 * time.Millisecond)
	defer tick.Stop()
	var rnd renderer
	var prompt string
	var pendingPaste []byte
	var runErr error

loop:
	for {
		select {
		case err := <-quit:
			runErr = err
			break loop
		case <-interrupt:
			break loop
		case <-winch:
			cols, rows = termSize(out)
			st.resizeMirror(cols, rows)
			sendSize(conn, pane, cols, rows)
		case batch := <-items:
			for _, it := range batch {
				if prompt != "" {
					if _, ok := promptAnswer(it); ok && len(pendingPaste) > 0 {
						_ = conn.Send(&protocol.PaneInput{PaneID: pane, Data: input.EncodePasteBytes(pendingPaste, st.modes().BracketedPaste)})
					}
					pendingPaste = nil
					prompt = ""
					st.markDirty()
					continue
				}
				switch it.kind {
				case itemPaste:
					if policy.PasteNeedsWarningBytes(it.paste) {
						pendingPaste = append([]byte(nil), it.paste...)
						prompt = fmt.Sprintf("Paste %d bytes containing newlines or control characters? [y/N]", len(it.paste))
						st.markDirty()
						continue
					}
					_ = conn.Send(&protocol.PaneInput{PaneID: pane, Data: input.EncodePasteBytes(it.paste, st.modes().BracketedPaste)})
				case itemEvent:
					if it.ev.mods == modCtrl && it.ev.key == keyRune && it.ev.rune == 'q' {
						break loop
					}
					_ = conn.Send(&protocol.PaneInput{PaneID: pane, Data: encodeEvent(it.ev, st.modes())})
				case itemText:
					_ = conn.Send(&protocol.PaneInput{PaneID: pane, Data: encodeText(it.text, st.modes())})
				}
			}
		case <-tick.C:
			if !st.takeDirty() {
				break
			}
			st.mu.Lock()
			frame := rnd.frame(st.mirror, prompt)
			st.mu.Unlock()
			if len(frame) > 0 {
				_, _ = out.Write(frame)
			}
		}
	}
	close(done)
	wg.Wait()
	return runErr
}

// promptAnswer interprets one input item as a y/N answer.
func promptAnswer(it item) (string, bool) {
	switch it.kind {
	case itemEvent:
		if it.ev.key == keyRune && (it.ev.rune == 'y' || it.ev.rune == 'Y') && it.ev.mods == 0 {
			return "y", true
		}
	case itemText:
		if len(it.text) == 1 && (it.text[0] == 'y' || it.text[0] == 'Y') {
			return "y", true
		}
	case itemPaste:
		return "", false
	}
	return "", false
}

// state holds the mirror and its update flag.
type state struct {
	conn   *client.Conn
	pane   protocol.PaneID
	mu     sync.Mutex
	mirror *client.Mirror
	dirty  bool
	ended  bool
	reason string
}

func (s *state) markDirty() {
	s.mu.Lock()
	s.dirty = true
	s.mu.Unlock()
}

func (s *state) takeDirty() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.dirty
	s.dirty = false
	return d
}

func (s *state) modes() vt.Modes {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mirror.Modes()
}

func (s *state) resizeMirror(cols, rows int) {
	s.mu.Lock()
	s.mirror.Reset(cols, rows)
	s.dirty = true
	s.mu.Unlock()
}

// apply folds one core message into the mirror.
func (s *state) apply(m protocol.Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch m := m.(type) {
	case *protocol.PaneFull:
		if m.PaneID == s.pane {
			s.mirror.ApplyFull(m.Snapshot)
			s.dirty = true
		}
	case *protocol.PaneDamageUpdate:
		if m.PaneID == s.pane {
			if s.mirror.ApplyDamage(m.Damage) {
				s.dirty = true
			}
		}
	case *protocol.PaneStateUpdate:
		if m.PaneID == s.pane {
			s.mirror.ApplyState(m.State)
			s.dirty = true
		}
	case *protocol.PaneChanged:
		if m.PaneID == s.pane && m.State != protocol.PaneRunning {
			s.ended = true
			s.reason = "pane ended"
		}
	case *protocol.SessionClosed:
		s.ended = true
		s.reason = "session ended"
	}
}

// readConn serves messages from the core until it closes.
func readConn(s *state, _ chan<- error) error {
	for {
		msg, err := s.conn.Read()
		if err != nil {
			return fmt.Errorf("tui: connection lost: %w", err)
		}
		switch m := msg.(type) {
		case *protocol.PolicyRequest:
			// No clipboard or dialog channel here; deny and release the core.
			_ = s.conn.Send(&protocol.PolicyReply{RequestID: m.RequestID})
		default:
			s.apply(msg)
			s.mu.Lock()
			ended, reason := s.ended, s.reason
			s.mu.Unlock()
			if ended {
				return errors.New("tui: " + reason)
			}
		}
	}
}

// readInput decodes terminal input and delivers batches to the event loop.
func readInput(in *os.File, items chan<- []item, quit chan<- error, done <-chan struct{}) {
	pending := make([]byte, 0, 4096)
	buf := make([]byte, 4096)
	timer := time.NewTimer(time.Hour)
	if !timer.Stop() {
		<-timer.C
	}
	readCh := make(chan int, 1)
	readErr := make(chan error, 1)
	go func() {
		for {
			n, err := in.Read(buf)
			if err != nil {
				select {
				case readErr <- err:
				case <-done:
				}
				return
			}
			select {
			case readCh <- n:
			case <-done:
				return
			}
		}
	}()
	deliver := func(decoded []item) bool {
		if len(decoded) == 0 {
			return true
		}
		select {
		case items <- decoded:
			return true
		case <-done:
			return false
		}
	}
	for {
		select {
		case n := <-readCh:
			pending = append(pending, buf[:n]...)
			decoded, consumed, incomplete := parse(pending, false)
			pending = append(pending[:0], pending[consumed:]...)
			if !deliver(decoded) {
				return
			}
			if incomplete {
				timer.Reset(flushDelay)
			} else if len(pending) == 0 {
				timer.Stop()
			}
		case <-timer.C:
			decoded, consumed, _ := parse(pending, true)
			pending = append(pending[:0], pending[consumed:]...)
			if !deliver(decoded) {
				return
			}
		case err := <-readErr:
			select {
			case quit <- fmt.Errorf("tui: input: %w", err):
			case <-done:
			}
			return
		case <-done:
			return
		}
	}
}

// attach joins or creates a session and returns its first snapshot messages.
func attach(conn *client.Conn, want protocol.SessionID, cols, rows int) (*protocol.Attached, []protocol.Message, error) {
	sid, err := chooseSession(conn.HelloOK().Sessions, want)
	if err != nil {
		return nil, nil, err
	}
	if sid == 0 {
		return createSession(conn, cols, rows)
	}
	if err := conn.Send(&protocol.Attach{SessionID: sid, Mode: protocol.AttachController}); err != nil {
		return nil, nil, fmt.Errorf("tui: attach: %w", err)
	}
	attached, pending, err := waitAttached(conn)
	if err == nil {
		return attached, pending, nil
	}
	if want != 0 {
		return nil, nil, err
	}
	// Another controller won the slot; create our own session instead.
	return createSession(conn, cols, rows)
}

func createSession(conn *client.Conn, cols, rows int) (*protocol.Attached, []protocol.Message, error) {
	if err := conn.Send(&protocol.CreateSession{
		Name:   "term",
		Grid:   protocol.GridSize{Cols: uint16(cols), Rows: uint16(rows)},
		CellPx: protocol.CellSize{W: 8, H: 16},
	}); err != nil {
		return nil, nil, fmt.Errorf("tui: create session: %w", err)
	}
	return waitAttached(conn)
}

func waitAttached(conn *client.Conn) (*protocol.Attached, []protocol.Message, error) {
	var pending []protocol.Message
	for i := 0; i < 16; i++ {
		m, err := conn.Read()
		if err != nil {
			return nil, nil, fmt.Errorf("tui: waiting for attach: %w", err)
		}
		switch m := m.(type) {
		case *protocol.Attached:
			return m, pending, nil
		case *protocol.Error:
			return nil, nil, m
		default:
			pending = append(pending, m)
		}
	}
	return nil, nil, errors.New("tui: core did not answer attach")
}

// chooseSession returns the newest free session, or zero to create one.
func chooseSession(sessions []protocol.SessionSummary, want protocol.SessionID) (protocol.SessionID, error) {
	if want != 0 {
		for _, s := range sessions {
			if s.ID == want {
				return want, nil
			}
		}
		return 0, fmt.Errorf("tui: session %d is not live", want)
	}
	for i := len(sessions) - 1; i >= 0; i-- {
		if sessions[i].Controllers == 0 {
			return sessions[i].ID, nil
		}
	}
	return 0, nil
}

// activePane returns the focused pane of the active tab.
func activePane(a *protocol.Attached) protocol.PaneID {
	for _, tab := range a.Tabs {
		if tab.TabID == a.ActiveTab && tab.ActivePane != 0 {
			return tab.ActivePane
		}
	}
	if len(a.PaneIDs) > 0 {
		return a.PaneIDs[0]
	}
	return 0
}

// sendSize tells the core the pane's grid size.
func sendSize(conn *client.Conn, pane protocol.PaneID, cols, rows int) {
	_ = conn.Send(&protocol.SetPaneSize{
		PaneID: pane, Cols: uint16(cols), Rows: uint16(rows),
		CellPx: protocol.CellSize{W: 8, H: 16},
	})
}

// encodeEvent converts a parsed key event to pane input for the current
// modes, falling back to literal text when nothing else applies.
func encodeEvent(ev keyEvent, modes vt.Modes) []byte {
	in := toInput(ev)
	if b := input.EncodeEvent(in, modes); len(b) > 0 {
		return b
	}
	if in.Key == input.KeyRune {
		return input.EncodeText(string(in.Rune))
	}
	return nil
}

// encodeText forwards literal text, using the kitty text grammar when the
// application asked for all keys to be reported as escapes.
func encodeText(text []byte, modes vt.Modes) []byte {
	if modes.KittyKeyboardFlags&input.KittyReportAllKeys != 0 {
		out := make([]byte, 0, len(text)+8)
		for _, r := range string(text) {
			out = append(out, input.EncodeEvent(input.Event{Key: input.KeyRune, Rune: r}, modes)...)
		}
		return out
	}
	return input.EncodeText(string(text))
}

func toInput(ev keyEvent) input.Event {
	return input.Event{Key: inputKey(ev.key), Rune: ev.rune, Mods: inputMods(ev.mods)}
}

func inputMods(m mods) input.Mods {
	var out input.Mods
	if m&modCtrl != 0 {
		out |= input.Ctrl
	}
	if m&modAlt != 0 {
		out |= input.Alt
	}
	if m&modShift != 0 {
		out |= input.Shift
	}
	return out
}

func inputKey(k keyID) input.Key {
	switch k {
	case keyNone:
		return input.KeyNone
	case keyRune:
		return input.KeyRune
	case keyEnter:
		return input.KeyEnter
	case keyTab:
		return input.KeyTab
	case keyBackspace:
		return input.KeyBackspace
	case keyEscape:
		return input.KeyEscape
	case keyDelete:
		return input.KeyDelete
	case keyInsert:
		return input.KeyInsert
	case keyHome:
		return input.KeyHome
	case keyEnd:
		return input.KeyEnd
	case keyPageUp:
		return input.KeyPageUp
	case keyPageDown:
		return input.KeyPageDown
	case keyUp:
		return input.KeyUp
	case keyDown:
		return input.KeyDown
	case keyLeft:
		return input.KeyLeft
	case keyRight:
		return input.KeyRight
	case keyF1:
		return input.KeyF1
	case keyF2:
		return input.KeyF2
	case keyF3:
		return input.KeyF3
	case keyF4:
		return input.KeyF4
	case keyF5:
		return input.KeyF5
	case keyF6:
		return input.KeyF6
	case keyF7:
		return input.KeyF7
	case keyF8:
		return input.KeyF8
	case keyF9:
		return input.KeyF9
	case keyF10:
		return input.KeyF10
	case keyF11:
		return input.KeyF11
	case keyF12:
		return input.KeyF12
	default:
		return input.KeyNone
	}
}
