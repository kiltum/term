package control

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/server"
)

// startEpochCore starts a core on path with in-process fake workers. Unlike
// startControlCore the server handle is returned so a test can end the epoch
// explicitly and start a fresh one.
func startEpochCore(t *testing.T, path string) *server.Server {
	t.Helper()
	var (
		mu      sync.Mutex
		workers []*fakeWorker
	)
	srv, err := server.Start(server.Options{
		Path:        path,
		CoreVersion: "test",
		Session:     protocol.WorkerSessionConfig{Name: "/bin/sh", Args: []string{"-l"}},
		NewWorker: func(pane protocol.PaneID, _ protocol.GridSize, _ protocol.CellSize, _ protocol.WorkerSessionConfig) (server.Worker, error) {
			w := newFakeWorker(pane)
			mu.Lock()
			workers = append(workers, w)
			mu.Unlock()
			return w, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

// TestEpochGuardRefusesStaleSessionID pins the core-epoch guard: session ids
// are per-epoch counters, so after the core restarts (minting a new
// generation) an attach for an id learned in the previous epoch must be
// refused instead of silently hitting whatever new session owns that number.
func TestEpochGuardRefusesStaleSessionID(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "term-epoch-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "core.sock")
	ctx := context.Background()

	// Epoch one: one session, id 1.
	srv1 := startEpochCore(t, path)
	mgr := NewManager(path)
	sess, err := mgr.Create(ctx, CreateRequest{Name: "one", Command: "true"})
	if err != nil {
		t.Fatalf("Create epoch 1: %v", err)
	}
	if sess.ID() != 1 {
		t.Fatalf("epoch-1 session id = %d, want 1 (fresh core)", sess.ID())
	}
	_ = sess.Close()
	_ = srv1.Close()

	// Epoch two: a fresh core mints a new generation and numbers its first
	// session 1 again — a different session with the same id.
	srv2 := startEpochCore(t, path)
	t.Cleanup(func() { _ = srv2.Close() })
	mgr2 := NewManager(path)
	created, err := mgr2.Create(ctx, CreateRequest{Name: "reused", Command: "true"})
	if err != nil {
		t.Fatalf("Create epoch 2: %v", err)
	}
	defer func() { _ = created.Close() }()

	// The first manager still remembers id 1 from epoch one; attaching must
	// be refused, not silently land on the epoch-two session.
	if _, err := mgr.Attach(ctx, 1, true); err == nil {
		t.Fatal("stale-id attach was accepted across core epochs")
	} else if !strings.Contains(err.Error(), "core restarted") {
		t.Fatalf("attach error = %v, want the epoch refusal", err)
	}

	// An id learned in the current epoch still attaches.
	sessions, _, err := mgr2.ListMeta(ctx)
	if err != nil {
		t.Fatalf("ListMeta epoch 2: %v", err)
	}
	if len(sessions) == 0 {
		t.Fatal("epoch 2 listed no sessions")
	}
	fresh := sessions[0].ID
	if _, err := mgr2.Attach(ctx, fresh, true); err != nil {
		t.Fatalf("attach to current-epoch id %d: %v", fresh, err)
	}
}
