package server

import (
	"strings"
	"testing"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/core"
	"github.com/kiltum/term/internal/protocol"
)

func createSession(t *testing.T, c *client.Conn, name string) *protocol.Attached {
	t.Helper()
	if err := c.Send(&protocol.CreateSession{Name: name, Grid: protocol.GridSize{Cols: 40, Rows: 10}, CellPx: protocol.CellSize{W: 8, H: 16}}); err != nil {
		t.Fatal(err)
	}
	return readUntil[*protocol.Attached](t, c)
}

func expectErrorCode(t *testing.T, c *client.Conn, msg protocol.Message) {
	t.Helper()
	if err := c.Send(msg); err != nil {
		t.Fatal(err)
	}
	perr := readUntil[*protocol.Error](t, c)
	if perr.Code != protocol.CodeNotController {
		t.Fatalf("%s: error = %+v, want %s", msg.Type(), perr, protocol.CodeNotController)
	}
}

// TestCrossSessionCommandsAreRejected covers the one-controller/observer rule:
// being a controller of one session must not grant access to another session's
// panes, tabs or lifecycle.
func TestCrossSessionCommandsAreRejected(t *testing.T) {
	s, path := startTestServer(t)
	a := dialTestMeta(t, path)
	b := dialTestMeta(t, path)
	sessA := createSession(t, a, "A")
	_ = createSession(t, b, "B")
	paneA := sessA.PaneIDs[0]

	for _, msg := range []protocol.Message{
		&protocol.PaneInput{PaneID: paneA, Data: []byte("x")},
		&protocol.SetPaneSize{PaneID: paneA, Cols: 10, Rows: 5, CellPx: protocol.CellSize{W: 8, H: 16}},
		&protocol.SplitPane{PaneID: paneA, Direction: protocol.SplitRight},
		&protocol.ClosePane{PaneID: paneA},
		&protocol.SetActivePane{PaneID: paneA},
		&protocol.CreateTab{SessionID: sessA.SessionID},
		&protocol.PaneScrollRequest{PaneID: paneA, MaxRows: 10},
		&protocol.RenameSession{SessionID: sessA.SessionID, Name: "hijacked"},
	} {
		expectErrorCode(t, b, msg)
	}

	// A split gives B a real node and tab id to target.
	if err := a.Send(&protocol.SplitPane{PaneID: paneA, Direction: protocol.SplitRight}); err != nil {
		t.Fatal(err)
	}
	topo := readUntil[*protocol.Topology](t, a)
	node := topo.Tabs[0].Root.NodeID
	tab := topo.Tabs[0].TabID
	expectErrorCode(t, b, &protocol.SetRatio{NodeID: node, Ratio: 7000})
	expectErrorCode(t, b, &protocol.CloseTab{TabID: tab})
	expectErrorCode(t, b, &protocol.SetActiveTab{TabID: tab})

	// The target session and its pane are untouched.
	if _, ok := s.Workspace().Session(core.SessionID(sessA.SessionID)); !ok {
		t.Fatal("cross-session ClosePane closed the target session")
	}
	if info, ok := s.Workspace().Pane(core.PaneID(paneA)); !ok || info.SessionID != core.SessionID(sessA.SessionID) {
		t.Fatalf("target pane = %+v, %v", info, ok)
	}

	// An observer of A cannot write to A either.
	obs := dialTestMeta(t, path)
	if err := obs.Send(&protocol.Attach{
		SessionID: sessA.SessionID, Mode: protocol.AttachObserver,
		Grid: protocol.GridSize{Cols: 40, Rows: 10}, CellPx: protocol.CellSize{W: 8, H: 16},
	}); err != nil {
		t.Fatal(err)
	}
	readUntil[*protocol.Attached](t, obs)
	expectErrorCode(t, obs, &protocol.PaneInput{PaneID: paneA, Data: []byte("x")})
	expectErrorCode(t, obs, &protocol.Shutdown{})
}

func TestUnattachedClientCannotReadHistory(t *testing.T) {
	s, path := startTestServer(t)
	a := dialTestMeta(t, path)
	sess := createSession(t, a, "A")
	pane := sess.PaneIDs[0]
	_ = s

	idle := dialTestMeta(t, path)
	expectErrorCode(t, idle, &protocol.PaneScrollRequest{PaneID: pane, MaxRows: 10})
}

func TestShutdownRequiresController(t *testing.T) {
	s, path := startTestServer(t)
	idle := dialTestMeta(t, path)
	expectErrorCode(t, idle, &protocol.Shutdown{})
	select {
	case <-s.Done():
		t.Fatal("unattached shutdown stopped the core")
	default:
	}
}

func TestPolicyReplyRequiresTargetClient(t *testing.T) {
	s, path := startTestServer(t)
	a := dialTestMeta(t, path)
	b := dialTestMeta(t, path)
	req := protocol.RequestID(77)
	s.mu.Lock()
	s.policyWait[req] = policyWait{pane: 1, workerReq: 5, client: a.ClientID()}
	s.mu.Unlock()

	expectErrorCode(t, b, &protocol.PolicyReply{RequestID: req, Allowed: true})
	s.mu.Lock()
	_, still := s.policyWait[req]
	s.mu.Unlock()
	if !still {
		t.Fatal("spoofed reply removed the pending decision")
	}
}

func TestCreateSessionNameSanitized(t *testing.T) {
	_, path := startTestServer(t)
	c := dialTestMeta(t, path)
	if err := c.Send(&protocol.CreateSession{
		Name: "\x1b[31mred\x1b[0m\xe2\x80\xae",
		Grid: protocol.GridSize{Cols: 40, Rows: 10},
	}); err != nil {
		t.Fatal(err)
	}
	att := readUntil[*protocol.Attached](t, c)
	_ = att
	if err := c.Send(&protocol.ListSessions{}); err != nil {
		t.Fatal(err)
	}
	list := readUntil[*protocol.SessionList](t, c)
	if len(list.Sessions) != 1 {
		t.Fatalf("sessions = %+v", list.Sessions)
	}
	got := list.Sessions[0].Name
	if strings.ContainsAny(got, "\x1b") || containsBidi(got) {
		t.Fatalf("sanitized session name = %q", got)
	}
	if !strings.Contains(got, "red") {
		t.Fatalf("sanitized session name lost its text: %q", got)
	}
}
