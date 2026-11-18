package workerproc

import (
	"io"
	"os"
	"testing"
	"time"

	"github.com/kiltum/term/internal/protocol"
)

// rwPair joins two os.Pipes into a ReadWriter per side; closing either side's
// writer makes the other side's reader see EOF, like the core's socketpair.
type rwPair struct {
	a, b readWriter
}

type readWriter struct {
	r *os.File
	w *os.File
}

func (e readWriter) Read(p []byte) (int, error)  { return e.r.Read(p) }
func (e readWriter) Write(p []byte) (int, error) { return e.w.Write(p) }

// newRWPair wires test-side (a) and worker-side (b) views of two pipes.
func newRWPair() (rwPair, func()) {
	tr, tw, err1 := os.Pipe() // test -> worker
	br, bw, err2 := os.Pipe() // worker -> test
	if err1 != nil || err2 != nil {
		tw.Close()
		bw.Close()
		return rwPair{}, nil
	}
	return rwPair{
		a: readWriter{r: tr, w: bw},
		b: readWriter{r: br, w: tw},
	}, func() {
		tr.Close()
		tw.Close()
		br.Close()
		bw.Close()
	}
}

// TestSnapshotGenerationNeverRegresses pins the frame-ordering fix: the full
// snapshot and the damage stream are captured and sent by one goroutine, so a
// client never sees damage frames labeled with a generation older than the
// last full snapshot it received.
func TestSnapshotGenerationNeverRegresses(t *testing.T) {
	pair, closeAll := newRWPair()
	if closeAll == nil {
		t.Fatal("pipe setup failed")
	}
	defer closeAll()

	runErr := make(chan error, 1)
	go func() { runErr <- Run(pair.b) }()

	tx := protocol.NewWriter(pair.a, protocol.DefaultLimits())
	init := &protocol.WorkerInit{
		Major: protocol.MajorVersion, Minor: protocol.MinorVersion,
		Limits: protocol.DefaultLimits(), PaneID: 7,
		Config: protocol.WorkerSessionConfig{Name: "/bin/sh", Args: []string{"-c", "i=0; while [ $i -lt 2000 ]; do echo row$i; i=$((i+1)); done"}},
		Grid:   protocol.GridSize{Cols: 40, Rows: 5},
		CellPx: protocol.CellSize{W: 8, H: 16},
	}
	if err := tx.WriteMessage(init); err != nil {
		t.Fatal(err)
	}

	var (
		ready     = make(chan struct{})
		violation = make(chan string, 4)
		enough    = make(chan struct{})
	)
	rx := protocol.NewReader(pair.a, protocol.DefaultLimits())
	lastFull := uint64(0)
	sawFull, sawDamage := false, false
	go func() {
		defer close(enough)
		n := 0
		for {
			m, err := rx.ReadMessage()
			if err != nil {
				return
			}
			n++
			switch f := m.(type) {
			case *protocol.WorkerFull:
				sawFull = true
				if f.Snapshot.Generation < lastFull {
					violation <- "full snapshot generation regressed"
				}
				lastFull = f.Snapshot.Generation
			case *protocol.WorkerDamage:
				sawDamage = true
				if lastFull != 0 && f.Damage.Generation != lastFull {
					violation <- "damage generation older than last full"
				}
			}
			if !sawFull {
				if _, ok := m.(*protocol.WorkerReady); ok {
					close(ready)
				}
			}
			if sawFull && sawDamage && n > 100 {
				return
			}
		}
	}()

	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("worker never became ready")
	}

	if err := tx.WriteMessage(&protocol.WorkerSetInterest{PaneID: 7, WantDamage: true}); err != nil {
		t.Fatal(err)
	}
	for g := uint64(2); g <= 8; g++ {
		if err := tx.WriteMessage(&protocol.WorkerSnapshotRequest{PaneID: 7, Generation: g}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}

	select {
	case <-enough:
	case <-time.After(5 * time.Second):
	}
	closeAll()
	select {
	case v := <-violation:
		t.Fatalf("ordering violated: %s", v)
	default:
	}
	if !sawFull || !sawDamage {
		t.Fatalf("expected snapshots and damage, got full=%v damage=%v", sawFull, sawDamage)
	}
	_ = io.EOF
}
