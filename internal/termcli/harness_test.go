package termcli

import (
	"errors"
	"io"
	"sync"
	"testing"

	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/server"
	"github.com/kiltum/term/vt"
)

// miniWorker is a minimal in-process pane worker for CLI tests: it reports
// ready and one full frame, then stays quiet.
type miniWorker struct {
	pane protocol.PaneID
	recv chan protocol.Message
	done chan struct{}
	once sync.Once
}

func newMiniWorker(pane protocol.PaneID) *miniWorker {
	return &miniWorker{pane: pane, recv: make(chan protocol.Message, 16), done: make(chan struct{})}
}

func (w *miniWorker) Send(msg protocol.Message) error {
	switch m := msg.(type) {
	case *protocol.WorkerInit:
		w.push(&protocol.WorkerReady{PaneID: m.PaneID, Major: protocol.MajorVersion, Minor: protocol.MinorVersion})
		w.push(w.fullFrame())
	case *protocol.WorkerSnapshotRequest:
		w.push(w.fullFrame())
	case *protocol.WorkerShutdown:
		w.exit()
	}
	return nil
}

func (w *miniWorker) fullFrame() *protocol.WorkerFull {
	return &protocol.WorkerFull{PaneID: w.pane, Snapshot: protocol.PaneSnapshot{
		Generation: 1,
		State:      protocol.PaneState{Cols: 40, Rows: 1, Cursor: vt.Cursor{Visible: true}},
		Rows:       []protocol.CellRow{{Index: 0, Cells: []vt.Cell{{Rune: '$', Width: 1}}}},
	}}
}

func (w *miniWorker) push(m protocol.Message) {
	select {
	case w.recv <- m:
	case <-w.done:
	}
}

func (w *miniWorker) Recv() (protocol.Message, error) {
	select {
	case m, ok := <-w.recv:
		if !ok {
			return nil, io.EOF
		}
		return m, nil
	case <-w.done:
		return nil, errors.New("closed")
	}
}

func (w *miniWorker) Close() error { w.exit(); return nil }

func (w *miniWorker) Done() <-chan struct{} { return w.done }

func (w *miniWorker) exit() { w.once.Do(func() { close(w.done) }) }

func startCLICore(t *testing.T, path string) *server.Server {
	t.Helper()
	srv, err := server.Start(server.Options{
		Path:        path,
		CoreVersion: "test",
		Session:     protocol.WorkerSessionConfig{Name: "/bin/sh"},
		NewWorker: func(pane protocol.PaneID, _ protocol.GridSize, _ protocol.CellSize, _ protocol.WorkerSessionConfig) (server.Worker, error) {
			return newMiniWorker(pane), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return srv
}
