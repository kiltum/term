package tui

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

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
	// PasteWarn warns before sending pastes with newlines or control bytes.
	// Nil keeps the safe default (true).
	PasteWarn *bool
	// PasteMaxBytes bounds one paste; zero uses the 1 MiB default.
	PasteMaxBytes int
	// In and Out default to stdin and stdout.
	In, Out *os.File
}

const (
	flushDelay = 25 * time.Millisecond
	// maxPasteInput bounds buffered terminal input while an unclosed bracketed
	// paste is accumulated. It matches the largest configurable paste.
	maxPasteInput = 256 << 20
)

// clampGrid keeps a terminal's reported size inside the protocol's grid
// limits so the attach Hello and resize messages stay valid.
func clampGrid(cols, rows int) (int, int) {
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	if cols > protocol.MaxGridCols {
		cols = protocol.MaxGridCols
	}
	if rows > protocol.MaxGridRows {
		rows = protocol.MaxGridRows
	}
	return cols, rows
}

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
	cols, rows := clampGrid(termSize(out))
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
	hello := func(cols, rows int) protocol.Hello {
		return protocol.Hello{
			AttachMode: protocol.AttachController,
			Grid:       protocol.GridSize{Cols: uint16(cols), Rows: uint16(rows)},
			CellPx:     protocol.CellSize{W: 8, H: 16},
			ClientName: "term-tui",
			Features: []protocol.Feature{
				{Name: protocol.FeatureSessionMetadata, Version: 2},
				{Name: protocol.FeatureSharedSession, Version: 1},
				{Name: protocol.FeatureCoreHandoff, Version: 1},
			},
		}
	}
	conn, err := connectFn(hello(cols, rows))
	if err != nil {
		return err
	}
	// Enter raw mode only after ssh has connected: interactive password,
	// one-time-code and host-key prompts need the terminal's normal line mode.
	restoreTerm, err := enterRaw(in)
	if err != nil {
		_ = conn.Close()
		return err
	}
	defer restoreTerm()
	defer func() { _ = conn.Close() }()

	// The UI proper (including the picker) starts here; keep errors above on
	// a clean terminal.
	_, _ = fmt.Fprint(out, "\x1b[?1049h\x1b[?2004h\x1b[?25l")
	// Restore the terminal on the way out; the outer title cannot be read
	// back reliably, so clear the one the frames set.
	defer func() {
		_, _ = fmt.Fprint(out, "\x1b[0m\x1b[0 q\x1b[?25h\x1b[?2004l\x1b[?1049l\x1b]0;\a")
	}()

	pasteWarn := true
	if opts.PasteWarn != nil {
		pasteWarn = *opts.PasteWarn
	}
	pasteMax := opts.PasteMaxBytes
	if pasteMax <= 0 {
		pasteMax = 1 << 20
	}
	if pasteMax > maxPasteInput {
		pasteMax = maxPasteInput
	}

	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	defer signal.Stop(winch)
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(interrupt)

	done := make(chan struct{})
	items := make(chan []item, 8)
	quit := make(chan error, 1)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		readInput(in, items, quit, done)
	}()
	finish := func(err error) error {
		close(done)
		// readConn blocks in conn.Read and cannot see done; close the
		// connection before waiting or detach deadlocks.
		_ = conn.Close()
		wg.Wait()
		return err
	}

	// Choose a session: an explicit id, the only session, the picker for
	// several, or a new session when there is none.
	target := opts.SessionID
	create := false
	if target == 0 {
		sessions := conn.HelloOK().Sessions
		switch {
		case len(sessions) == 1:
			target = sessions[0].ID
		case len(sessions) >= 2:
			pk := newPicker(sessions, fetchMeta(conn), cols, rows)
			sid, perr := runPicker(pk, out, items, quit, winch, interrupt)
			if errors.Is(perr, errPickerQuit) {
				return finish(nil)
			}
			if perr != nil {
				return finish(perr)
			}
			if sid == 0 {
				create = true
			} else {
				target = sid
			}
		default:
			create = true
		}
	}

	var (
		attached *protocol.Attached
		pending  []protocol.Message
		mode     protocol.AttachMode
	)
	if create {
		attached, pending, err = createSession(conn, cols, rows)
		mode = protocol.AttachController
	} else {
		attached, pending, mode, err = attachSession(conn, target)
	}
	if err != nil {
		return finish(err)
	}
	pane := activePane(attached)
	if pane == 0 {
		return finish(errors.New("tui: session has no pane"))
	}
	target = attached.SessionID

	st := &state{
		conn: conn, pane: pane, mirror: client.NewMirror(cols, rows), dirty: true,
		readOnly:  mode == protocol.AttachObserver,
		canResize: mode.Resize(),
	}
	for _, msg := range pending {
		st.apply(msg)
	}
	if st.canResize {
		sendSize(conn, pane, cols, rows)
	}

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
			if !errors.Is(err, errTUILost) || target == 0 {
				runErr = err
				break loop
			}
			// The core is being replaced (or the link blipped): reconnect and
			// reattach to the same session with a fresh mirror (ADR 0020).
			newConn, newAttached, newPending, newMode, rerr := reconnectTUI(
				connectFn, hello(cols, rows), target,
			)
			if rerr != nil {
				runErr = err
				break loop
			}
			_ = conn.Close()
			conn = newConn
			pending = newPending
			pane = activePane(newAttached)
			if pane == 0 {
				runErr = errors.New("tui: session has no pane")
				break loop
			}
			st = &state{
				conn: conn, pane: pane, mirror: client.NewMirror(cols, rows), dirty: true,
				readOnly:  newMode == protocol.AttachObserver,
				canResize: newMode.Resize(),
			}
			for _, msg := range pending {
				st.apply(msg)
			}
			if st.canResize {
				sendSize(conn, pane, cols, rows)
			}
			wg.Add(1)
			go func(s *state) {
				defer wg.Done()
				if err := readConn(s, quit); err != nil {
					select {
					case quit <- err:
					case <-done:
					}
				}
			}(st)
			continue
		case <-interrupt:
			break loop
		case <-winch:
			cols, rows = clampGrid(termSize(out))
			if st.canResize {
				st.resizeMirror(cols, rows)
				sendSize(conn, pane, cols, rows)
			}
		case batch := <-items:
			for _, it := range batch {
				if st.readOnly {
					// The pane belongs to another controller; only detaching
					// is meaningful here.
					if it.kind == itemEvent && it.ev.mods == modCtrl && it.ev.key == keyRune && it.ev.rune == 'q' {
						break loop
					}
					continue
				}
				if prompt != "" {
					if _, ok := promptAnswer(it); ok && len(pendingPaste) > 0 {
						if err := st.sendPaste(conn, pane, pendingPaste); err != nil {
							runErr = err
							break loop
						}
					}
					pendingPaste = nil
					prompt = ""
					st.markDirty()
					continue
				}
				switch it.kind {
				case itemPaste:
					data := it.paste
					truncated := false
					if len(data) > pasteMax {
						data = truncateUTF8Bytes(data, pasteMax)
						truncated = true
					}
					if truncated || (pasteWarn && policy.PasteNeedsWarningBytes(data)) {
						pendingPaste = append([]byte(nil), data...)
						if truncated {
							prompt = fmt.Sprintf("Paste %d bytes (truncated from %d)? [y/N]", len(data), len(it.paste))
						} else {
							prompt = fmt.Sprintf("Paste %d bytes containing newlines or control characters? [y/N]", len(data))
						}
						st.markDirty()
						continue
					}
					if err := st.sendPaste(conn, pane, data); err != nil {
						runErr = err
						break loop
					}
				case itemEvent:
					if it.ev.mods == modCtrl && it.ev.key == keyRune && it.ev.rune == 'q' {
						break loop
					}
					if err := conn.Send(&protocol.PaneInput{PaneID: pane, Data: encodeEvent(it.ev, st.modes())}); err != nil {
						runErr = err
						break loop
					}
				case itemText:
					if err := conn.Send(&protocol.PaneInput{PaneID: pane, Data: encodeText(it.text, st.modes())}); err != nil {
						runErr = err
						break loop
					}
				}
			}
		case <-tick.C:
			if !st.takeDirty() {
				break
			}
			status := prompt
			if status == "" && st.readOnly {
				status = "read-only: another client controls this session · Ctrl+Q detach"
			}
			st.mu.Lock()
			frame := rnd.frame(st.mirror, status, cols, rows)
			st.mu.Unlock()
			if len(frame) > 0 {
				_, _ = out.Write(frame)
			}
		}
	}
	return finish(runErr)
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
	// readOnly marks an observer attachment: input and resize are ignored.
	// canResize is false for a shared input-only attachment (another client
	// owns the geometry), which may still type.
	readOnly  bool
	canResize bool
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
var errTUILost = errors.New("tui: connection lost")

func readConn(s *state, _ chan<- error) error {
	for {
		msg, err := s.conn.Read()
		if err != nil {
			return fmt.Errorf("%w: %w", errTUILost, err)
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

// reconnectTUI redials and reattaches after a transport loss. A core handoff
// usually completes in well under a second; six seconds of retries covers a
// slow restart while keeping Ctrl+Q responsive afterwards.
func reconnectTUI(connect func(protocol.Hello) (*client.Conn, error), hello protocol.Hello, target protocol.SessionID) (*client.Conn, *protocol.Attached, []protocol.Message, protocol.AttachMode, error) {
	var lastErr error
	for attempt := 0; attempt < 30; attempt++ {
		if attempt > 0 {
			time.Sleep(200 * time.Millisecond)
		}
		conn, err := connect(hello)
		if err != nil {
			lastErr = err
			continue
		}
		attached, pending, mode, err := attachSession(conn, target)
		if err != nil {
			_ = conn.Close()
			lastErr = err
			continue
		}
		return conn, attached, pending, mode, nil
	}
	return nil, nil, nil, 0, lastErr
}

// readInput decodes terminal input and delivers batches to the event loop.
func readInput(in *os.File, items chan<- []item, quit chan<- error, done <-chan struct{}) {
	pending := make([]byte, 0, 4096)
	buf := make([]byte, 4096)
	timer := time.NewTimer(time.Hour)
	if !timer.Stop() {
		<-timer.C
	}
	readCh := make(chan []byte, 1)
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
			chunk := append([]byte(nil), buf[:n]...)
			select {
			case readCh <- chunk:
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
		case chunk := <-readCh:
			if len(pending)+len(chunk) > maxPasteInput {
				select {
				case quit <- fmt.Errorf("tui: input exceeded %d bytes (unterminated paste?)", maxPasteInput):
				case <-done:
				}
				return
			}
			pending = append(pending, chunk...)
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

// attachSession joins an existing session. A free session is taken as the
// controller. When another client owns it, a shared-session core accepts an
// input-only attachment so the user can type without changing the remote
// window's size; an older core falls back to read-only observation.
func attachSession(conn *client.Conn, sid protocol.SessionID) (*protocol.Attached, []protocol.Message, protocol.AttachMode, error) {
	if err := conn.Send(&protocol.Attach{SessionID: sid, Mode: protocol.AttachController}); err != nil {
		return nil, nil, 0, fmt.Errorf("tui: attach: %w", err)
	}
	attached, pending, err := waitAttached(conn)
	if err == nil {
		return attached, pending, protocol.AttachController, nil
	}
	var perr *protocol.Error
	if !errors.As(err, &perr) || perr.Code != protocol.CodeNotController {
		return nil, nil, 0, err
	}
	if conn.Supports(protocol.FeatureSharedSession) > 0 {
		if err := conn.Send(&protocol.Attach{SessionID: sid, Mode: protocol.AttachInput}); err != nil {
			return nil, nil, 0, fmt.Errorf("tui: shared attach: %w", err)
		}
		attached, pending, err = waitAttached(conn)
		if err == nil {
			return attached, pending, protocol.AttachInput, nil
		}
		if !errors.As(err, &perr) || perr.Code != protocol.CodeNotController {
			return nil, nil, 0, err
		}
	}
	if err := conn.Send(&protocol.Attach{SessionID: sid, Mode: protocol.AttachObserver}); err != nil {
		return nil, nil, 0, fmt.Errorf("tui: observe: %w", err)
	}
	attached, pending, err = waitAttached(conn)
	if err != nil {
		return nil, nil, 0, err
	}
	return attached, pending, protocol.AttachObserver, nil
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

// fetchMeta requests session titles and working directories for the picker.
// Metadata is an enhancement; a core without it yields a nil map.
func fetchMeta(conn *client.Conn) map[protocol.SessionID]protocol.SessionMeta {
	if conn.Supports(protocol.FeatureSessionMetadata) < 1 {
		return nil
	}
	if err := conn.Send(&protocol.ListSessionMeta{}); err != nil {
		return nil
	}
	for i := 0; i < 8; i++ {
		m, err := conn.Read()
		if err != nil {
			return nil
		}
		switch r := m.(type) {
		case *protocol.SessionMetaList:
			out := make(map[protocol.SessionID]protocol.SessionMeta, len(r.Sessions))
			for _, meta := range r.Sessions {
				out[meta.Summary.ID] = meta
			}
			return out
		case *protocol.Error:
			return nil
		}
	}
	return nil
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
	if in.Key == input.KeyRune && in.Mods&(input.Ctrl|input.Alt) == 0 {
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

// sendPaste sends one bracketed paste in bounded PaneInput chunks and stops on
// the first send error so a partial stream is reported.
func (s *state) sendPaste(conn *client.Conn, pane protocol.PaneID, data []byte) error {
	bracketed := s.modes().BracketedPaste
	for _, chunk := range input.PasteChunks(data, bracketed, input.MaxChunkSize) {
		if err := conn.Send(&protocol.PaneInput{PaneID: pane, Data: chunk}); err != nil {
			return err
		}
	}
	return nil
}

// truncateUTF8Bytes cuts data to at most limit bytes without splitting a rune.
func truncateUTF8Bytes(data []byte, limit int) []byte {
	if len(data) <= limit {
		return data
	}
	data = data[:limit]
	for len(data) > 0 {
		r, size := utf8.DecodeLastRune(data)
		if r != utf8.RuneError || size > 1 {
			break
		}
		data = data[:len(data)-1]
	}
	return data
}
