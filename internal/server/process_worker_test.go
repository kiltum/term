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
	deadline := time.Now().Add(3 * time.Second)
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
