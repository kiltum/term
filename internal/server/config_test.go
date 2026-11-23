package server

import (
	"sync"
	"testing"

	"github.com/kiltum/term/internal/protocol"
)

// scrollbacks returns every WorkerSetScrollback sent to the worker.
func (w *scriptedWorker) scrollbacks() []protocol.WorkerSetScrollback {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []protocol.WorkerSetScrollback
	for _, m := range w.sent {
		if s, ok := m.(*protocol.WorkerSetScrollback); ok {
			out = append(out, *s)
		}
	}
	return out
}

// TestSessionConfigGetAndReload pins the core side of the config split:
// clients read the resolved config instead of parsing a file, and a reload
// updates scrollback on live workers without touching per-session overrides.
func TestSessionConfigGetAndReload(t *testing.T) {
	path := shortSocket(t)
	var (
		mu     sync.Mutex
		byPane = make(map[protocol.PaneID]*scriptedWorker)
	)
	base := protocol.WorkerSessionConfig{Name: "/bin/sh", Args: []string{"-l"}, Scrollback: 1000}
	s, err := Start(Options{
		Path:        path,
		CoreVersion: "test",
		Session:     base,
		NewWorker: func(pid protocol.PaneID, _ protocol.GridSize, _ protocol.CellSize, _ protocol.WorkerSessionConfig) (Worker, error) {
			w := newScriptedWorker()
			mu.Lock()
			byPane[pid] = w
			mu.Unlock()
			return w, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	c := dialShared(t, path)
	if err := c.Send(&protocol.CreateSession{Name: "config", Grid: protocol.GridSize{Cols: 80, Rows: 24}}); err != nil {
		t.Fatal(err)
	}
	att := readUntil[*protocol.Attached](t, c)
	worker := func(pid protocol.PaneID) *scriptedWorker {
		mu.Lock()
		defer mu.Unlock()
		return byPane[pid]
	}
	worker(att.PaneIDs[0]).recv <- &protocol.WorkerReady{
		PaneID:   att.PaneIDs[0],
		Features: []protocol.Feature{{Name: protocol.FeatureCoreHandoff, Version: 1}},
	}

	if err := c.Send(&protocol.GetSessionConfig{SessionID: att.SessionID}); err != nil {
		t.Fatal(err)
	}
	cfg := readUntil[*protocol.SessionConfig](t, c)
	if cfg.SessionID != att.SessionID || cfg.Config.Name != "/bin/sh" || cfg.Config.Scrollback != 1000 {
		t.Fatalf("resolved config = %+v, want the core defaults", cfg)
	}

	// A per-session override is remembered and returned instead.
	if err := c.Send(&protocol.CreateSessionEx{
		Name: "agent", Grid: protocol.GridSize{Cols: 80, Rows: 24},
		Config: protocol.WorkerSessionConfig{Name: "/bin/zsh", Scrollback: 2000},
	}); err != nil {
		t.Fatal(err)
	}
	over := readUntil[*protocol.Attached](t, c)
	worker(over.PaneIDs[0]).recv <- &protocol.WorkerReady{
		PaneID:   over.PaneIDs[0],
		Features: []protocol.Feature{{Name: protocol.FeatureCoreHandoff, Version: 1}},
	}
	if err := c.Send(&protocol.GetSessionConfig{SessionID: over.SessionID}); err != nil {
		t.Fatal(err)
	}
	if got := readUntil[*protocol.SessionConfig](t, c); got.Config.Name != "/bin/zsh" || got.Config.Scrollback != 2000 {
		t.Fatalf("override config = %+v, want /bin/zsh scrollback 2000", got)
	}

	// A reload changes the default and reaches workers without an override.
	next := base
	next.Scrollback = 5000
	s.UpdateSessionConfig(next)
	if sizes := worker(att.PaneIDs[0]).scrollbacks(); len(sizes) != 1 || sizes[0].Scrollback != 5000 {
		t.Fatalf("default session scrollback updates = %+v, want one 5000 update", sizes)
	}
	if sizes := worker(over.PaneIDs[0]).scrollbacks(); len(sizes) != 0 {
		t.Fatalf("override session got a scrollback update: %+v", sizes)
	}
}
