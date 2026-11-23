package server

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/core"
	"github.com/kiltum/term/internal/protocol"
)

func shortSocket(t *testing.T) string {
	t.Helper()
	// macOS Unix socket paths are limited to ~104 bytes; t.TempDir includes
	// the test name and can exceed that.
	dir, err := os.MkdirTemp("/tmp", "term-srv-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "core.sock")
}

func startTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	path := shortSocket(t)
	s, err := Start(Options{Path: path, CoreVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, path
}

func dialTest(t *testing.T, path string) *client.Conn {
	t.Helper()
	c, err := client.Dial(path, protocol.Hello{
		ClientName: "test",
		AttachMode: protocol.AttachController,
		Grid:       protocol.GridSize{Cols: 80, Rows: 24},
		CellPx:     protocol.CellSize{W: 8, H: 16},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestHandshakeListCreateAndSplit(t *testing.T) {
	_, path := startTestServer(t)
	c := dialTest(t, path)
	if c.ClientID() == 0 {
		t.Fatal("client id was not assigned")
	}
	if c.HelloOK().CoreVersion != "test" {
		t.Fatalf("core version = %q", c.HelloOK().CoreVersion)
	}

	if err := c.Send(&protocol.ListSessions{}); err != nil {
		t.Fatal(err)
	}
	msg, err := c.Read()
	if err != nil {
		t.Fatal(err)
	}
	list, ok := msg.(*protocol.SessionList)
	if !ok || len(list.Sessions) != 0 {
		t.Fatalf("initial list = %+v", msg)
	}

	if err := c.Send(&protocol.CreateSession{Name: "main", Grid: protocol.GridSize{Cols: 80, Rows: 24}}); err != nil {
		t.Fatal(err)
	}
	msg, err = c.Read()
	if err != nil {
		t.Fatal(err)
	}
	att, ok := msg.(*protocol.Attached)
	if !ok || att.SessionID == 0 || len(att.PaneIDs) != 1 {
		t.Fatalf("create reply = %+v", msg)
	}
	pane := att.PaneIDs[0]

	if err := c.Send(&protocol.SplitPane{PaneID: pane, Direction: protocol.SplitRight}); err != nil {
		t.Fatal(err)
	}
	msg, err = c.Read()
	if err != nil {
		t.Fatal(err)
	}
	topo, ok := msg.(*protocol.Topology)
	if !ok || topo.SessionID != att.SessionID || len(topo.Tabs[0].Root.Children) != 2 {
		t.Fatalf("split topology = %+v", msg)
	}

	// Closing one side leaves the other and emits a new topology.
	if err := c.Send(&protocol.ClosePane{PaneID: pane}); err != nil {
		t.Fatal(err)
	}
	msg, err = c.Read()
	if err != nil {
		t.Fatal(err)
	}
	topo, ok = msg.(*protocol.Topology)
	if !ok || topo.Tabs[0].Root.PaneID == 0 {
		t.Fatalf("close topology = %+v", msg)
	}
}

func TestSecondControllerRejected(t *testing.T) {
	_, path := startTestServer(t)
	first := dialTest(t, path)
	if err := first.Send(&protocol.CreateSession{Name: "one"}); err != nil {
		t.Fatal(err)
	}
	msg, err := first.Read()
	if err != nil {
		t.Fatal(err)
	}
	att := msg.(*protocol.Attached)

	second := dialTest(t, path)
	if err := second.Send(&protocol.Attach{SessionID: att.SessionID, Mode: protocol.AttachController}); err != nil {
		t.Fatal(err)
	}
	msg, err = second.Read()
	if err != nil {
		t.Fatal(err)
	}
	perr, ok := msg.(*protocol.Error)
	if !ok || perr.Code != protocol.CodeNotController {
		t.Fatalf("second controller reply = %+v", msg)
	}
}

func TestShutdownClosesServer(t *testing.T) {
	s, path := startTestServer(t)
	c := dialTest(t, path)
	if err := c.Send(&protocol.CreateSession{Name: "admin"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Read(); err != nil {
		t.Fatal(err)
	}
	if err := c.Send(&protocol.Shutdown{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("server did not stop")
	}
	_ = s.Close()
}

func TestObserverCannotMutate(t *testing.T) {
	_, path := startTestServer(t)
	first := dialTest(t, path)
	if err := first.Send(&protocol.CreateSession{Name: "one"}); err != nil {
		t.Fatal(err)
	}
	msg, err := first.Read()
	if err != nil {
		t.Fatal(err)
	}
	att := msg.(*protocol.Attached)

	observer, err := client.Dial(path, protocol.Hello{ClientName: "observer", AttachMode: protocol.AttachObserver})
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close()
	if err := observer.Send(&protocol.Attach{SessionID: att.SessionID, Mode: protocol.AttachObserver}); err != nil {
		t.Fatal(err)
	}
	if _, err := observer.Read(); err != nil { // ATTACHED
		t.Fatal(err)
	}
	if err := observer.Send(&protocol.SplitPane{PaneID: att.PaneIDs[0], Direction: protocol.SplitRight}); err != nil {
		t.Fatal(err)
	}
	msg, err = observer.Read()
	if err != nil {
		t.Fatal(err)
	}
	perr, ok := msg.(*protocol.Error)
	if !ok || perr.Code != protocol.CodeNotController {
		t.Fatalf("observer split = %+v", msg)
	}
}

func TestLastSessionCloseStopsCore(t *testing.T) {
	s, path := startTestServer(t)
	c := dialTest(t, path)
	if err := c.Send(&protocol.CreateSession{Name: "one"}); err != nil {
		t.Fatal(err)
	}
	msg, err := c.Read()
	if err != nil {
		t.Fatal(err)
	}
	att := msg.(*protocol.Attached)
	if err := c.Send(&protocol.ClosePane{PaneID: att.PaneIDs[0]}); err != nil {
		t.Fatal(err)
	}
	msg, err = c.Read()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := msg.(*protocol.SessionClosed); !ok {
		t.Fatalf("last close = %+v", msg)
	}
	select {
	case <-s.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("core did not exit after its last session")
	}
}

func TestCreateTabAndSetActiveTab(t *testing.T) {
	_, path := startTestServer(t)
	c := dialTest(t, path)
	if err := c.Send(&protocol.CreateSession{Name: "tabs"}); err != nil {
		t.Fatal(err)
	}
	msg, err := c.Read()
	if err != nil {
		t.Fatal(err)
	}
	att := msg.(*protocol.Attached)
	if len(att.Tabs) != 1 || att.ActiveTab != att.Tabs[0].TabID {
		t.Fatalf("initial tabs = %+v", att)
	}
	first := att.Tabs[0].TabID
	if err := c.Send(&protocol.CreateTab{SessionID: att.SessionID}); err != nil {
		t.Fatal(err)
	}
	msg, err = c.Read()
	if err != nil {
		t.Fatal(err)
	}
	topo, ok := msg.(*protocol.Topology)
	if !ok || len(topo.Tabs) != 2 || topo.ActiveTab == first {
		t.Fatalf("new tab topology = %+v", msg)
	}
	if err := c.Send(&protocol.SetActiveTab{TabID: first}); err != nil {
		t.Fatal(err)
	}
	msg, err = c.Read()
	if err != nil {
		t.Fatal(err)
	}
	topo, ok = msg.(*protocol.Topology)
	if !ok || topo.ActiveTab != first {
		t.Fatalf("active tab = %+v", msg)
	}
}

func TestCreateSessionRollsBackOnWorkerFailure(t *testing.T) {
	path := shortSocket(t)
	s, err := Start(Options{
		Path:        path,
		CoreVersion: "test",
		NewWorker: func(protocol.PaneID, protocol.GridSize, protocol.CellSize, protocol.WorkerSessionConfig) (Worker, error) {
			return nil, errors.New("spawn failed")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	c := dialTest(t, path)
	if err := c.Send(&protocol.CreateSession{Name: "ghost", Grid: protocol.GridSize{Cols: 80, Rows: 24}}); err != nil {
		t.Fatal(err)
	}
	msg, err := c.Read()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := msg.(*protocol.Error); !ok {
		t.Fatalf("create reply = %+v, want ERROR", msg)
	}
	if n := s.Workspace().SessionCount(); n != 0 {
		t.Fatalf("sessions = %d, want 0 after a failed spawn", n)
	}
}

func TestSessionCloseReportsWorkingDirectory(t *testing.T) {
	var got string
	path := shortSocket(t)
	s, err := Start(Options{
		Path:         path,
		CoreVersion:  "test",
		OnSessionDir: func(dir string) { got = dir },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	c := dialTest(t, path)
	if err := c.Send(&protocol.CreateSession{Name: "work", Grid: protocol.GridSize{Cols: 80, Rows: 24}}); err != nil {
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
	if err := s.Workspace().SetPaneCWD(core.PaneID(att.PaneIDs[0]), "/tmp/work"); err != nil {
		t.Fatal(err)
	}
	if err := c.Send(&protocol.ClosePane{PaneID: att.PaneIDs[0]}); err != nil {
		t.Fatal(err)
	}
	for {
		msg, err := c.Read()
		if err != nil {
			break
		}
		if _, ok := msg.(*protocol.SessionClosed); ok {
			break
		}
	}
	if got != "/tmp/work" {
		t.Fatalf("reported directory = %q, want /tmp/work", got)
	}
}

func TestSplitDepthCap(t *testing.T) {
	_, path := startTestServer(t)
	c := dialTest(t, path)
	if err := c.Send(&protocol.CreateSession{Name: "deep", Grid: protocol.GridSize{Cols: 80, Rows: 24}}); err != nil {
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
	pane := att.PaneIDs[0]
	for i := 0; i < protocol.MaxTopologyDepth-1; i++ {
		if err := c.Send(&protocol.SplitPane{PaneID: pane, Direction: protocol.SplitRight}); err != nil {
			t.Fatal(err)
		}
		msg, err := c.Read()
		if err != nil {
			t.Fatalf("split %d: %v", i, err)
		}
		if _, ok := msg.(*protocol.Topology); !ok {
			t.Fatalf("split %d reply = %+v", i, msg)
		}
	}
	if err := c.Send(&protocol.SplitPane{PaneID: pane, Direction: protocol.SplitRight}); err != nil {
		t.Fatal(err)
	}
	msg, err = c.Read()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := msg.(*protocol.Error); !ok {
		t.Fatalf("over-deep split reply = %+v, want ERROR", msg)
	}
}

func TestWorkerConfigWithCWD(t *testing.T) {
	base := protocol.WorkerSessionConfig{Dir: "/base"}
	if got := workerConfigWithCWD(base, "/tmp/current"); got.Dir != "/tmp/current" {
		t.Fatalf("absolute cwd = %q, want /tmp/current", got.Dir)
	}
	if got := workerConfigWithCWD(base, "relative"); got.Dir != "/base" {
		t.Fatalf("relative cwd = %q, want /base", got.Dir)
	}
	if got := workerConfigWithCWD(base, ""); got.Dir != "/base" {
		t.Fatalf("empty cwd = %q, want /base", got.Dir)
	}
}

// TestDeleteSessionRacesSplit pins the topology serialization: a split that is
// mid-spawn when a delete arrives must not leave a worker slot (or process)
// behind after the session is gone.
func TestDeleteSessionRacesSplit(t *testing.T) {
	path := shortSocket(t)
	var calls atomic.Int32
	var startedOnce sync.Once
	started := make(chan struct{})
	release := make(chan struct{})
	s, err := Start(Options{
		Path:        path,
		CoreVersion: "test",
		NewWorker: func(protocol.PaneID, protocol.GridSize, protocol.CellSize, protocol.WorkerSessionConfig) (Worker, error) {
			if calls.Add(1) > 1 {
				startedOnce.Do(func() { close(started) })
				<-release
			}
			return newScriptedWorker(), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	owner := dialTest(t, path)
	if err := owner.Send(&protocol.CreateSession{Name: "race", Grid: protocol.GridSize{Cols: 80, Rows: 24}}); err != nil {
		t.Fatal(err)
	}
	att := readUntil[*protocol.Attached](t, owner)

	// Start the split; its worker spawn blocks, holding the topology lock.
	if err := owner.Send(&protocol.SplitPane{PaneID: att.PaneIDs[0], Direction: protocol.SplitRight}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("split never reached the worker factory")
	}

	killer := dialTestDelete(t, path)
	if err := killer.Send(&protocol.DeleteSession{SessionID: att.SessionID}); err != nil {
		t.Fatal(err)
	}
	// Give the delete time to queue behind the split's topology lock.
	time.Sleep(100 * time.Millisecond)
	close(release)

	readUntil[*protocol.SessionClosed](t, killer)
	waitFor(t, 5*time.Second, func() bool {
		return s.workerCount() == 0 && s.Workspace().SessionCount() == 0
	})
}
