package workerproc

import (
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/worker"
	"github.com/kiltum/term/vt"
)

func TestWorkerProcessSnapshotAndShutdown(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	done := make(chan error, 1)
	go func() { done <- Run(server) }()

	w := protocol.NewWriter(client, protocol.DefaultLimits())
	r := protocol.NewReader(client, protocol.DefaultLimits())
	if err := w.WriteMessage(&protocol.WorkerInit{
		Major:  protocol.MajorVersion,
		Minor:  protocol.MinorVersion,
		Limits: protocol.DefaultLimits(),
		PaneID: 9,
		Config: protocol.WorkerSessionConfig{
			Name: "/bin/sh",
			Args: []string{"-c", "printf 'hi'; sleep 10"},
		},
		Grid:   protocol.GridSize{Cols: 10, Rows: 3},
		CellPx: protocol.CellSize{W: 8, H: 16},
	}); err != nil {
		t.Fatal(err)
	}
	msg, err := r.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	if ready, ok := msg.(*protocol.WorkerReady); !ok || ready.PaneID != 9 || ready.PID <= 0 {
		t.Fatalf("ready = %+v", msg)
	}
	if err := w.WriteMessage(&protocol.WorkerSnapshotRequest{PaneID: 9, Generation: 5}); err != nil {
		t.Fatal(err)
	}
	var full *protocol.WorkerFull
	deadline := time.Now().Add(3 * time.Second)
	_ = client.SetReadDeadline(deadline)
	for full == nil {
		msg, err := r.ReadMessage()
		if err != nil {
			t.Fatalf("read snapshot: %v", err)
		}
		if f, ok := msg.(*protocol.WorkerFull); ok {
			full = f
		}
	}
	if full.PaneID != 9 || full.Snapshot.Generation != 5 || len(full.Snapshot.Rows) != 3 {
		t.Fatalf("full = %+v", full)
	}
	if full.Snapshot.State.Rows != 3 || full.Snapshot.State.Cols != 10 {
		t.Fatalf("state = %+v", full.Snapshot.State)
	}

	// Keep consuming frames so the worker's output goroutine can never block
	// on the unbuffered net.Pipe after the snapshot; otherwise a shutdown can
	// race a pending damage/state write and leave Run stuck.
	_ = client.SetReadDeadline(time.Time{})
	go func() {
		for {
			if _, err := r.ReadMessage(); err != nil {
				return
			}
		}
	}()

	if err := w.WriteMessage(&protocol.WorkerShutdown{}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("worker did not stop")
	}
}

func TestWorkerProcessExitsAfterSnapshot(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	done := make(chan error, 1)
	go func() { done <- Run(server) }()
	w := protocol.NewWriter(client, protocol.DefaultLimits())
	r := protocol.NewReader(client, protocol.DefaultLimits())
	if err := w.WriteMessage(&protocol.WorkerInit{
		Major: protocol.MajorVersion, Minor: protocol.MinorVersion, Limits: protocol.DefaultLimits(), PaneID: 1,
		Config: protocol.WorkerSessionConfig{Name: "/bin/sh", Args: []string{"-c", "exit 0"}},
		Grid:   protocol.GridSize{Cols: 80, Rows: 24}, CellPx: protocol.CellSize{W: 8, H: 16},
	}); err != nil {
		t.Fatal(err)
	}
	_ = client.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := r.ReadMessage(); err != nil { // READY
		t.Fatal(err)
	}
	if err := w.WriteMessage(&protocol.WorkerSnapshotRequest{PaneID: 1, Generation: 1}); err != nil {
		t.Fatal(err)
	}
	for {
		msg, err := r.ReadMessage()
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		if _, ok := msg.(*protocol.WorkerExit); ok {
			break
		}
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("Run did not return")
	}
}

func TestWorkerProcessExitsWithChild(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	done := make(chan error, 1)
	go func() { done <- Run(server) }()
	w := protocol.NewWriter(client, protocol.DefaultLimits())
	r := protocol.NewReader(client, protocol.DefaultLimits())
	if err := w.WriteMessage(&protocol.WorkerInit{
		Major: protocol.MajorVersion, Minor: protocol.MinorVersion, Limits: protocol.DefaultLimits(), PaneID: 1,
		Config: protocol.WorkerSessionConfig{Name: "/bin/sh", Args: []string{"-c", "exit 0"}},
		Grid:   protocol.GridSize{Cols: 10, Rows: 3}, CellPx: protocol.CellSize{W: 8, H: 16},
	}); err != nil {
		t.Fatal(err)
	}
	_ = client.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		msg, err := r.ReadMessage()
		if err != nil {
			t.Fatalf("read exit: %v", err)
		}
		if _, ok := msg.(*protocol.WorkerExit); ok {
			break
		}
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("Run did not return after child exit")
	}
}

func TestSendSnapshotIncludesProgramStatus(t *testing.T) {
	f := &worker.Frame{
		PaneID:         9,
		Cols:           10,
		Rows:           3,
		ProgramChanged: true,
		Programs:       []vt.ProgramStatus{{State: vt.ProgramBlocked}},
	}
	var msgs []protocol.Message
	err := sendSnapshot(func(m protocol.Message) error {
		msgs = append(msgs, m)
		return nil
	}, f, 5, new(atomic.Uint64))
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 {
		t.Fatalf("snapshot messages = %d, want full and program: %#v", len(msgs), msgs)
	}
	if _, ok := msgs[0].(*protocol.WorkerFull); !ok {
		t.Fatalf("first snapshot message = %T, want WorkerFull", msgs[0])
	}
	prog, ok := msgs[1].(*protocol.WorkerProgram)
	if !ok || len(prog.Records) != 1 || prog.Records[0].State != vt.ProgramBlocked {
		t.Fatalf("second snapshot message = %#v", msgs[1])
	}
}

func TestWatchdogFiresAfterSilence(t *testing.T) {
	stop := make(chan struct{})
	defer close(stop)
	var armed atomic.Bool
	var last atomic.Int64
	armed.Store(true)
	last.Store(time.Now().Add(-time.Second).UnixNano())
	fired := make(chan struct{})
	go watchdog(stop, &armed, &last, 5*time.Millisecond, 20*time.Millisecond, func() { close(fired) })
	select {
	case <-fired:
	case <-time.After(time.Second):
		t.Fatal("watchdog did not fire after core silence")
	}
}

func TestWatchdogWaitsForArm(t *testing.T) {
	stop := make(chan struct{})
	var armed atomic.Bool
	var last atomic.Int64
	last.Store(time.Now().Add(-time.Second).UnixNano())
	done := make(chan struct{})
	go func() {
		watchdog(stop, &armed, &last, 5*time.Millisecond, 20*time.Millisecond, func() {
			t.Error("watchdog fired before pings were observed")
		})
		close(done)
	}()
	time.Sleep(50 * time.Millisecond)
	close(stop)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("watchdog did not stop")
	}
}
