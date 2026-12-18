// Package workerproc runs one pane worker process. It reads WORKER_INIT from
// the inherited channel, starts internal/worker.Pane and translates terminal
// frames/events to TERM-IPC/1 worker messages. It does not read config files.
package workerproc

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/session"
	"github.com/kiltum/term/internal/worker"
	"github.com/kiltum/term/vt"
)

// Run serves one worker connection until shutdown or child exit.
func Run(rw io.ReadWriter) error {
	if c, ok := rw.(io.Closer); ok {
		defer func() { _ = c.Close() }()
	}
	if f, ok := rw.(*os.File); ok {
		// The worker channel is inherited as fd 3; it must not leak into the
		// shell child or its descendants.
		syscall.CloseOnExec(int(f.Fd()))
	}
	r := protocol.NewReader(rw, protocol.DefaultLimits())
	first, err := r.ReadMessage()
	if err != nil {
		return fmt.Errorf("worker: read init: %w", err)
	}
	init, ok := first.(*protocol.WorkerInit)
	if !ok {
		return fmt.Errorf("worker: expected WORKER_INIT, got %s", first.Type())
	}
	if init.Major != protocol.MajorVersion {
		return fmt.Errorf("worker: major mismatch: core %d worker %d", init.Major, protocol.MajorVersion)
	}
	w := protocol.NewWriter(rw, init.Limits)
	send := func(m protocol.Message) error {
		if err := w.WriteMessage(m); err != nil {
			return fmt.Errorf("worker: send %s: %w", m.Type(), err)
		}
		return nil
	}

	p, err := worker.Start(worker.Config{
		PaneID: uint64(init.PaneID),
		CellW:  int(init.CellPx.W),
		CellH:  int(init.CellPx.H),
		Session: session.Config{
			Name:       init.Config.Name,
			Args:       append([]string(nil), init.Config.Args...),
			Env:        append([]string(nil), init.Config.Env...),
			Dir:        init.Config.Dir,
			Cols:       int(init.Grid.Cols),
			Rows:       int(init.Grid.Rows),
			Scrollback: int(init.Config.Scrollback),
		},
	})
	if err != nil {
		_ = send(&protocol.WorkerFatal{Code: protocol.CodeInternal, Message: err.Error()})
		return err
	}
	defer p.Close()
	if err := send(&protocol.WorkerReady{
		PaneID:   init.PaneID,
		PID:      int32(p.PID()),
		Major:    protocol.MajorVersion,
		Minor:    protocol.MinorVersion,
		Features: []protocol.Feature{{Name: protocol.FeatureCoreHandoff, Version: 1}},
	}); err != nil {
		return err
	}

	var (
		interest   atomic.Bool
		gen        atomic.Uint64
		pendGen    atomic.Uint64
		nextReq    atomic.Uint64
		stop       = make(chan struct{})
		snapReq    = make(chan struct{}, 1)
		historyReq = make(chan *protocol.WorkerHistoryRequest, 16)
		previewReq = make(chan *protocol.WorkerPreviewRequest, 16)
		inputCh    = make(chan []byte, 64)
		pauseReq   = make(chan uint64, 1)
		pauseAck   = make(chan struct{})
		resumeCh   = make(chan uint64, 1)
		stopOnce   sync.Once
		// Liveness is armed by the first WORKER_PING. Cores before v1.1.0
		// do not send pings, so their workers stay on the channel-EOF path.
		heartbeatArmed atomic.Bool
		lastCoreMsg    atomic.Int64
	)
	var parkedGen uint64
	gen.Store(1)
	// pendingSnapshot returns and clears a requested snapshot generation.
	pendingSnapshot := func() uint64 { return pendGen.Swap(0) }
	stopWorker := func() {
		stopOnce.Do(func() {
			close(stop)
			p.Close()
		})
	}

	// Watchdog: the channel is the worker's lifeline, but a wedged reader must
	// not leave an orphan burning CPU after its core disappears. Once the core
	// has demonstrated heartbeat support, exit if it goes silent too long.
	go watchdog(stop, &heartbeatArmed, &lastCoreMsg, workerWatchdogInterval, workerWatchdogTimeout, func() {
		slog.Warn("worker: core heartbeat lost; exiting", "pane", init.PaneID)
		stopWorker()
		os.Exit(0)
	})

	// Input writer: a child that stops reading its PTY must not block resize,
	// snapshot or shutdown commands on the core channel. Input waits in a
	// bounded queue; only the writer goroutine touches the PTY for writes.
	go func() {
		for {
			select {
			case <-stop:
				return
			case data := <-inputCh:
				// Backpressure, not loss: a large paste into a child that
				// reads slowly waits for queue space instead of dropping a
				// middle chunk. Oversized frames are rejected as a unit.
				for len(data) > 0 {
					err := p.Write(data)
					if err == nil {
						break
					}
					if !errors.Is(err, session.ErrWriteQueueFull) {
						// Do not write asynchronously after QUIESCED: input
						// failures are diagnostic, not protocol messages.
						slog.Debug("worker input", "err", err)
						break
					}
					if len(data) > session.MaxWriteFrameSize {
						slog.Debug("worker input dropped: frame too large", "bytes", len(data))
						break
					}
					select {
					case <-stop:
						return
					case <-time.After(5 * time.Millisecond):
					}
				}
			}
		}
	}()

	// Reader: commands from core.
	go func() {
		for {
			msg, err := r.ReadMessage()
			if err != nil {
				if !errors.Is(err, io.EOF) && !errors.Is(err, os.ErrClosed) {
					slog.Debug("worker read", "err", err)
				}
				stopWorker()
				return
			}
			lastCoreMsg.Store(time.Now().UnixNano())
			if _, ok := msg.(*protocol.WorkerPing); ok {
				heartbeatArmed.Store(true)
			}
			switch m := msg.(type) {
			case *protocol.WorkerInput:
				// The reader does not touch the PTY: copy out of the decoder's
				// buffer and hand the chunk to the input writer.
				data := append([]byte(nil), m.Data...)
				select {
				case inputCh <- data:
				case <-stop:
					return
				}
			case *protocol.WorkerResize:
				cw, ch := p.CellSize()
				if m.CellPx.W > 0 {
					cw = int(m.CellPx.W)
				}
				if m.CellPx.H > 0 {
					ch = int(m.CellPx.H)
				}
				if err := p.ResizePixels(int(m.Cols), int(m.Rows), int(m.Cols)*cw, int(m.Rows)*ch); err != nil {
					_ = send(&protocol.WorkerError{Code: protocol.CodeInternal, Message: err.Error()})
				}
			case *protocol.WorkerSnapshotRequest:
				// The reply is captured and sent by the output loop below:
				// one goroutine serializes capture with send, so wire order
				// equals capture order and a full snapshot can never be
				// followed on the wire by an older damage frame that the
				// client would accept against the new generation.
				pendGen.Store(m.Generation)
				select {
				case snapReq <- struct{}{}:
				default:
				}
			case *protocol.WorkerHistoryRequest:
				// Captured and sent by the output loop so a history page is
				// never reordered behind a newer full snapshot or eviction.
				select {
				case historyReq <- m:
				case <-stop:
					return
				}
			case *protocol.WorkerPreviewRequest:
				select {
				case previewReq <- m:
				case <-stop:
					return
				}
			case *protocol.WorkerSetInterest:
				interest.Store(m.WantDamage)
			case *protocol.WorkerSetScrollback:
				p.SetScrollback(int(m.Scrollback))
			case *protocol.WorkerQuiesce:
				// Ask the output loop to park at a frame boundary, then ack.
				select {
				case pauseReq <- m.Generation:
				case <-stop:
					return
				}
				select {
				case <-pauseAck:
				case <-stop:
					return
				}
				if err := send(&protocol.WorkerQuiesced{Generation: m.Generation}); err != nil {
					stopWorker()
					return
				}
				parkedGen = m.Generation
			case *protocol.WorkerAdopt:
				if parkedGen == 0 || m.Generation < parkedGen {
					// Not quiesced by this generation; ignore a stale request.
					continue
				}
				if m.Major != protocol.MajorVersion {
					_ = send(&protocol.WorkerFatal{Code: protocol.CodeInternal, Message: "handoff major mismatch"})
					stopWorker()
					return
				}
				if err := send(&protocol.WorkerAdopted{Generation: m.Generation, PaneID: init.PaneID}); err != nil {
					stopWorker()
					return
				}
				select {
				case resumeCh <- m.Generation:
				default:
				}
				parkedGen = 0
			case *protocol.WorkerResume:
				if parkedGen != 0 && m.Generation >= parkedGen {
					select {
					case resumeCh <- m.Generation:
					default:
					}
					parkedGen = 0
				}
			case *protocol.WorkerPing:
				// A ping while quiesced must not break the handoff boundary:
				// nothing is written after WORKER_QUIESCED except ADOPTED.
				if parkedGen != 0 {
					continue
				}
				if err := send(&protocol.WorkerPong{Sequence: m.Sequence}); err != nil {
					stopWorker()
					return
				}
			case *protocol.WorkerPolicyReply:
				// OSC 52 writes are client effects; no PTY response is needed.
			case *protocol.WorkerQueryBaseline:
				p.SetQueryBaseline(queryBaselineArgs(m.Baseline))
			case *protocol.WorkerShutdown:
				stopWorker()
				return
			}
		}
	}()

	// Output: coalesced damage and state, plus side-effect events. Snapshot
	// requests are serviced here too so one goroutine orders every frame.
	for {
		select {
		case <-stop:
			return nil
		case <-pauseReq:
			// No frames are written after this ack; the reader sends
			// WORKER_QUIESCED and the channel can change owners. A child exit
			// while parked is reported when the new core resumes the loop.
			select {
			case pauseAck <- struct{}{}:
			case <-stop:
				return nil
			}
			select {
			case <-resumeCh:
			case <-stop:
				return nil
			}
		case <-p.Done():
			// OSC 7501 ages out in-flight program status when the child exits;
			// forward those removals before the terminal reports the exit.
			p.ProgramStatusProcessExit()
			f := p.TakeFrame(false)
			_ = sendPrograms(send, f)
			_ = sendEvents(send, f, &nextReq)
			status, signal := exitStatus(p.Err())
			_ = send(&protocol.WorkerExit{PaneID: init.PaneID, Status: status, Signal: signal})
			stopWorker()
			return nil
		case <-snapReq:
			g := pendingSnapshot()
			if g == 0 {
				continue
			}
			gen.Store(g)
			f := p.TakeFrame(true)
			if err := sendSnapshot(send, f, g, &nextReq); err != nil {
				slog.Debug("worker snapshot", "err", err)
				stopWorker()
				return err
			}
		case m := <-historyReq:
			h, err := p.TakeHistory(int(m.First), int(m.Count))
			if err != nil {
				if err := send(&protocol.WorkerError{Code: protocol.CodeBadRequest, Message: err.Error(), RequestID: m.RequestID}); err != nil {
					stopWorker()
					return err
				}
				continue
			}
			if err := send(h.WorkerRows(uint64(init.PaneID), uint64(m.RequestID))); err != nil {
				stopWorker()
				return err
			}
		case m := <-previewReq:
			pv := p.TakePreview(int(m.Cols), int(m.Rows))
			if err := send(pv.WorkerPreview(uint64(init.PaneID), uint64(m.RequestID))); err != nil {
				stopWorker()
				return err
			}
		case <-p.Damage():
			f := p.TakeFrame(false)
			g := gen.Load()
			if interest.Load() {
				switch {
				case f.Damage.Full:
					g = gen.Add(1)
					if err := send(f.WorkerFull(g)); err != nil {
						stopWorker()
						return err
					}
				case len(f.Damage.Rows) > 0:
					if err := send(f.WorkerDamage(g)); err != nil {
						stopWorker()
						return err
					}
				default:
					if err := send(f.WorkerState(g)); err != nil {
						stopWorker()
						return err
					}
				}
			} else if err := send(f.WorkerState(g)); err != nil {
				stopWorker()
				return err
			}
			if err := sendPrograms(send, f); err != nil {
				stopWorker()
				return err
			}
			if err := sendEvents(send, f, &nextReq); err != nil {
				stopWorker()
				return err
			}
		}
	}
}

const (
	workerWatchdogInterval = 5 * time.Second
	workerWatchdogTimeout  = 60 * time.Second
)

// watchdog exits a worker whose core stopped answering after pings were
// observed. It is a backstop for a reader stuck in a syscall loop; the normal
// path is still the worker channel closing (EOF).
func watchdog(stop <-chan struct{}, armed *atomic.Bool, last *atomic.Int64, interval, timeout time.Duration, onStale func()) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
		if !armed.Load() {
			continue
		}
		if at := last.Load(); at != 0 && time.Since(time.Unix(0, at)) > timeout {
			onStale()
			return
		}
	}
}

// queryBaselineArgs converts the wire baseline into the vt screen's base
// colours, palette and cursor defaults. DECSCUSR 0 means the terminal default.
func queryBaselineArgs(b protocol.QueryBaseline) (vt.Color, vt.Color, vt.Color, vt.Palette, vt.CursorStyle, bool) {
	fg := vt.RGBColor(b.Foreground.R, b.Foreground.G, b.Foreground.B)
	bg := vt.RGBColor(b.Background.R, b.Background.G, b.Background.B)
	cursor := vt.RGBColor(b.Cursor.R, b.Cursor.G, b.Cursor.B)
	var palette vt.Palette
	for i, c := range b.Palette {
		palette[i] = vt.RGBColor(c.R, c.G, c.B)
	}
	style := vt.CursorBlock
	blink := false
	if b.CursorStyle >= 1 && b.CursorStyle <= 6 {
		style = vt.CursorStyle((b.CursorStyle - 1) / 2)
		blink = b.CursorStyle%2 == 1
	}
	return fg, bg, cursor, palette, style, blink
}

// sendSnapshot writes a full frame, any OSC 7501 state consumed by
// TakeFrame(true), and pending terminal events. Full snapshots do not carry
// program records, so the separate WORKER_PROGRAM is required.
func sendSnapshot(send func(protocol.Message) error, f *worker.Frame, generation uint64, nextReq *atomic.Uint64) error {
	if err := send(f.WorkerFull(generation)); err != nil {
		return err
	}
	if err := sendPrograms(send, f); err != nil {
		return err
	}
	return sendEvents(send, f, nextReq)
}

// sendPrograms forwards a full record set when the pane's OSC 7501 state
// changed. Full state keeps the per-report event path out of the wire and
// makes coalescing/dropped events irrelevant.
func sendPrograms(send func(protocol.Message) error, f *worker.Frame) error {
	if !f.ProgramChanged {
		return nil
	}
	return send(f.WorkerProgram())
}

// sendEvents forwards presentation-neutral terminal side effects. Clipboard
// requests get a fresh correlation id; image actions carry their placement
// payload.
func sendEvents(send func(protocol.Message) error, f *worker.Frame, next *atomic.Uint64) error {
	for _, ev := range f.Events {
		var id protocol.RequestID
		if ev.Kind == vt.EventClipboard {
			id = protocol.RequestID(next.Add(1))
		}
		pe, ok := worker.ProtocolEvent(ev, id)
		if !ok {
			continue
		}
		if err := send(&protocol.WorkerEvent{PaneID: protocol.PaneID(f.PaneID), Event: pe}); err != nil {
			return err
		}
	}
	return nil
}

func exitStatus(err error) (status, signal int32) {
	if err == nil {
		return 0, 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok {
			if ws.Signaled() {
				return 0, int32(ws.Signal())
			}
			return int32(ws.ExitStatus()), 0
		}
	}
	return -1, 0
}
