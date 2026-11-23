package workerproc

import (
	"testing"
	"time"

	"github.com/kiltum/term/internal/protocol"
)

// TestQuiesceAdoptResume pins the worker half of ADR 0020: after QUIESCED the
// only frame before ADOPTED is the adoption ack, adoption resumes output, and
// an aborted handoff can resume without a new owner.
func TestQuiesceAdoptResume(t *testing.T) {
	pair, closeAll := newRWPair()
	if closeAll == nil {
		t.Fatal("pipe setup failed")
	}
	defer closeAll()

	runErr := make(chan error, 1)
	go func() { runErr <- Run(pair.b) }()

	tx := protocol.NewWriter(pair.a, protocol.DefaultLimits())
	rx := protocol.NewReader(pair.a, protocol.DefaultLimits())
	if err := tx.WriteMessage(&protocol.WorkerInit{
		Major: protocol.MajorVersion, Minor: protocol.MinorVersion,
		Limits: protocol.DefaultLimits(), PaneID: 7,
		Config: protocol.WorkerSessionConfig{Name: "/bin/sh", Args: []string{"-c", "sleep 30"}},
		Grid:   protocol.GridSize{Cols: 40, Rows: 5},
		CellPx: protocol.CellSize{W: 8, H: 16},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := rx.ReadMessage(); err != nil { // WORKER_READY
		t.Fatal(err)
	}

	// Quiesce: frames may arrive before the ack, but not after it.
	if err := tx.WriteMessage(&protocol.WorkerQuiesce{Generation: 1}); err != nil {
		t.Fatal(err)
	}
	for {
		m, err := rx.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		if q, ok := m.(*protocol.WorkerQuiesced); ok {
			if q.Generation != 1 {
				t.Fatalf("quiesced generation = %d, want 1", q.Generation)
			}
			break
		}
	}

	if err := tx.WriteMessage(&protocol.WorkerAdopt{
		Generation: 1, Major: protocol.MajorVersion, Minor: protocol.MinorVersion,
		Limits: protocol.DefaultLimits(),
	}); err != nil {
		t.Fatal(err)
	}
	next, err := rx.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	if adopted, ok := next.(*protocol.WorkerAdopted); !ok || adopted.Generation != 1 || adopted.PaneID != 7 {
		t.Fatalf("frame after QUIESCED = %#v, want WORKER_ADOPTED", next)
	}

	// Adoption resumed output.
	if err := tx.WriteMessage(&protocol.WorkerSnapshotRequest{PaneID: 7, Generation: 2}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if time.Now().After(deadline) {
			t.Fatal("no snapshot after adoption")
		}
		m, err := rx.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		if full, ok := m.(*protocol.WorkerFull); ok {
			if full.Snapshot.Generation != 2 {
				t.Fatalf("snapshot generation = %d, want 2", full.Snapshot.Generation)
			}
			break
		}
	}

	// An aborted handoff must resume the original core, not park forever.
	if err := tx.WriteMessage(&protocol.WorkerQuiesce{Generation: 2}); err != nil {
		t.Fatal(err)
	}
	for {
		m, err := rx.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		if q, ok := m.(*protocol.WorkerQuiesced); ok && q.Generation == 2 {
			break
		}
	}
	if err := tx.WriteMessage(&protocol.WorkerResume{Generation: 2}); err != nil {
		t.Fatal(err)
	}
	if err := tx.WriteMessage(&protocol.WorkerSnapshotRequest{PaneID: 7, Generation: 3}); err != nil {
		t.Fatal(err)
	}
	for {
		m, err := rx.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		if full, ok := m.(*protocol.WorkerFull); ok {
			if full.Snapshot.Generation != 3 {
				t.Fatalf("snapshot generation = %d, want 3", full.Snapshot.Generation)
			}
			break
		}
	}

	if err := tx.WriteMessage(&protocol.WorkerShutdown{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-runErr:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not stop")
	}
}
