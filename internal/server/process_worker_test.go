package server

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/core"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/workerproc"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "__worker" {
		f := os.NewFile(3, "worker")
		if f == nil {
			fmt.Fprintln(os.Stderr, "missing worker channel")
			os.Exit(1)
		}
		if err := workerproc.Run(f); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestProcessWorkerStartsAndStops(t *testing.T) {
	path := shortSocket(t)
	s, err := Start(Options{
		Path:        path,
		CoreVersion: "test",
		Session: protocol.WorkerSessionConfig{
			Name: "/bin/sh",
			Args: []string{"-c", "printf hi; sleep 10"},
		},
		NewWorker: NewProcessWorker,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	c := dialTest(t, path)
	if err := c.Send(&protocol.CreateSession{Name: "proc", Grid: protocol.GridSize{Cols: 20, Rows: 5}, CellPx: protocol.CellSize{W: 8, H: 16}}); err != nil {
		t.Fatal(err)
	}
	msg, err := c.Read()
	if err != nil {
		t.Fatal(err)
	}
	att, ok := msg.(*protocol.Attached)
	if !ok || len(att.PaneIDs) != 1 {
		t.Fatalf("attached = %+v", msg)
	}
	pane := core.PaneID(att.PaneIDs[0])
	deadline := time.Now().Add(10 * time.Second)
	for {
		info, ok := s.Workspace().Pane(pane)
		if ok && info.State == core.PaneRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pane did not become running: %+v", info)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := c.Send(&protocol.ClosePane{PaneID: att.PaneIDs[0]}); err != nil {
		t.Fatal(err)
	}
	// The close reply may be a topology or a session-closed event; both mean
	// the worker was reaped.
	if _, err := c.Read(); err != nil {
		t.Fatalf("close read: %v", err)
	}
}

func TestHeadlessClientReceivesPaneContent(t *testing.T) {
	path := shortSocket(t)
	s, err := Start(Options{
		Path:        path,
		CoreVersion: "test",
		Session: protocol.WorkerSessionConfig{
			Name: "/bin/sh",
		},
		NewWorker: NewProcessWorker,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	c := dialTest(t, path)
	if err := c.Send(&protocol.CreateSession{Name: "headless", Grid: protocol.GridSize{Cols: 40, Rows: 10}, CellPx: protocol.CellSize{W: 8, H: 16}}); err != nil {
		t.Fatal(err)
	}
	msg, err := c.Read()
	if err != nil {
		t.Fatal(err)
	}
	att, ok := msg.(*protocol.Attached)
	if !ok || len(att.PaneIDs) != 1 {
		t.Fatalf("attached = %+v", msg)
	}
	mirror := client.NewMirror(1, 1)
	pane := att.PaneIDs[0]
	if err := c.Send(&protocol.PaneInput{PaneID: pane, Data: []byte("echo headless-ok\n")}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if time.Now().After(deadline) {
			t.Fatal("client never received the echoed text")
		}
		msg, err := c.Read()
		if err != nil {
			t.Fatal(err)
		}
		switch m := msg.(type) {
		case *protocol.PaneFull:
			mirror.ApplyFull(m.Snapshot)
		case *protocol.PaneDamageUpdate:
			mirror.ApplyDamage(m.Damage)
		case *protocol.PaneStateUpdate:
			mirror.ApplyState(m.State)
		}
		if containsText(mirror, "headless-ok") {
			return
		}
	}
}

func TestWorkerChildDoesNotInheritWorkerChannel(t *testing.T) {
	path := shortSocket(t)
	script := `if [ -e /dev/fd/3 ] || [ -e /proc/self/fd/3 ]; then printf inherited; else printf clean; fi`
	s, err := Start(Options{
		Path:        path,
		CoreVersion: "test",
		Session:     protocol.WorkerSessionConfig{Name: "/bin/sh", Args: []string{"-c", script}},
		NewWorker:   NewProcessWorker,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	c := dialTest(t, path)
	if err := c.Send(&protocol.CreateSession{Name: "fds", Grid: protocol.GridSize{Cols: 40, Rows: 5}, CellPx: protocol.CellSize{W: 8, H: 16}}); err != nil {
		t.Fatal(err)
	}
	msg, err := c.Read()
	if err != nil {
		t.Fatal(err)
	}
	att, ok := msg.(*protocol.Attached)
	if !ok || len(att.PaneIDs) != 1 {
		t.Fatalf("attached = %+v", msg)
	}
	mirror := client.NewMirror(1, 1)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if time.Now().After(deadline) {
			t.Fatal("pane never reported its fd state")
		}
		msg, err := c.Read()
		if err != nil {
			t.Fatal(err)
		}
		switch m := msg.(type) {
		case *protocol.PaneFull:
			mirror.ApplyFull(m.Snapshot)
		case *protocol.PaneDamageUpdate:
			mirror.ApplyDamage(m.Damage)
		case *protocol.PaneStateUpdate:
			mirror.ApplyState(m.State)
		}
		if containsText(mirror, "inherited") {
			t.Fatal("child shell inherited the worker channel descriptor")
		}
		if containsText(mirror, "clean") {
			return
		}
	}
}

func containsText(m *client.Mirror, want string) bool {
	for y := 0; y < 10; y++ {
		var got strings.Builder
		for _, c := range m.Row(y) {
			got.WriteString(m.CellText(c))
		}
		if strings.Contains(got.String(), want) {
			return true
		}
	}
	return false
}

func TestClientDetachKeepsSessionForReattach(t *testing.T) {
	path := shortSocket(t)
	s, err := Start(Options{
		Path:        path,
		CoreVersion: "test",
		Session:     protocol.WorkerSessionConfig{Name: "/bin/sh", Args: []string{"-c", "printf reattached; sleep 10"}},
		NewWorker:   NewProcessWorker,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	c1 := dialTest(t, path)
	if err := c1.Send(&protocol.CreateSession{Name: "detach", Grid: protocol.GridSize{Cols: 40, Rows: 10}, CellPx: protocol.CellSize{W: 8, H: 16}}); err != nil {
		t.Fatal(err)
	}
	msg, err := c1.Read()
	if err != nil {
		t.Fatal(err)
	}
	att := msg.(*protocol.Attached)
	_ = c1.Close()

	c2 := dialTest(t, path)
	if err := c2.Send(&protocol.Attach{SessionID: att.SessionID, Mode: protocol.AttachController}); err != nil {
		t.Fatal(err)
	}
	msg, err = c2.Read()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := msg.(*protocol.Attached); !ok {
		t.Fatalf("reattach reply = %+v", msg)
	}
	m := client.NewMirror(1, 1)
	deadline := time.Now().Add(10 * time.Second)
	for {
		if time.Now().After(deadline) {
			t.Fatal("reattached client did not receive pane content")
		}
		msg, err := c2.Read()
		if err != nil {
			t.Fatal(err)
		}
		switch mmsg := msg.(type) {
		case *protocol.PaneFull:
			m.ApplyFull(mmsg.Snapshot)
		case *protocol.PaneDamageUpdate:
			m.ApplyDamage(mmsg.Damage)
		case *protocol.PaneStateUpdate:
			m.ApplyState(mmsg.State)
		}
		if containsText(m, "reattached") {
			return
		}
	}
}

func TestWorkerExitEndsLastSessionAndCore(t *testing.T) {
	path := shortSocket(t)
	s, err := Start(Options{
		Path:        path,
		CoreVersion: "test",
		Session:     protocol.WorkerSessionConfig{Name: "/bin/sh", Args: []string{"-c", "exit 0"}},
		NewWorker:   NewProcessWorker,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	c := dialTest(t, path)
	if err := c.Send(&protocol.CreateSession{Name: "exit"}); err != nil {
		t.Fatal(err)
	}
	// The server broadcasts the full snapshot before it can read WORKER_EXIT;
	// keep the client reading so the test exercises the real flow.
	go func() {
		for {
			if _, err := c.Read(); err != nil {
				return
			}
		}
	}()
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		s.mu.Lock()
		workers := len(s.workers)
		closed := s.closed
		s.mu.Unlock()
		t.Fatalf("core did not exit: sessions=%d workers=%d closed=%v", len(s.Workspace().Sessions()), workers, closed)
	}
}

func TestProcessWorkerPaneIdentityEnv(t *testing.T) {
	path := shortSocket(t)
	s, err := Start(Options{
		Path:        path,
		CoreVersion: "test",
		Session: protocol.WorkerSessionConfig{
			Name: "/bin/sh",
			Args: []string{"-c", `printf 'env:%s:%s:%s' "$TERM_SESSION_ID" "$TERM_PANE_ID" "$TERM_CORE_SOCKET"; sleep 5`},
		},
		NewWorker: NewProcessWorker,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	c := dialTest(t, path)
	if err := c.Send(&protocol.CreateSession{Name: "env", Grid: protocol.GridSize{Cols: 120, Rows: 10}, CellPx: protocol.CellSize{W: 8, H: 16}}); err != nil {
		t.Fatal(err)
	}
	msg, err := c.Read()
	if err != nil {
		t.Fatal(err)
	}
	att, ok := msg.(*protocol.Attached)
	if !ok || len(att.PaneIDs) != 1 {
		t.Fatalf("attached = %+v", msg)
	}
	want := fmt.Sprintf("env:%d:%d:%s", att.SessionID, att.PaneIDs[0], path)
	mirror := client.NewMirror(1, 1)
	deadline := time.Now().Add(10 * time.Second)
	for {
		if time.Now().After(deadline) {
			t.Fatalf("pane never printed %q", want)
		}
		msg, err := c.Read()
		if err != nil {
			t.Fatal(err)
		}
		switch m := msg.(type) {
		case *protocol.PaneFull:
			mirror.ApplyFull(m.Snapshot)
		case *protocol.PaneDamageUpdate:
			mirror.ApplyDamage(m.Damage)
		case *protocol.PaneStateUpdate:
			mirror.ApplyState(m.State)
		}
		if containsText(mirror, want) {
			return
		}
	}
}
