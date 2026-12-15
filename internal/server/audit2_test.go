package server

import (
	"testing"

	"github.com/kiltum/term/internal/core"
	"github.com/kiltum/term/internal/protocol"
)

func TestUpdateSessionConfigPreservesResolvedDir(t *testing.T) {
	root := t.TempDir()
	ws := core.NewWorkspace()
	sid, _, err := ws.CreateSession("t")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{
		ws:                     ws,
		workers:                map[core.PaneID]*workerSlot{},
		sessionConfigs:         map[core.SessionID]protocol.WorkerSessionConfig{sid: {Dir: root, Scrollback: 100}},
		explicitSessionConfigs: map[core.SessionID]bool{},
	}
	s.UpdateSessionConfig(protocol.WorkerSessionConfig{Name: "/bin/sh", Scrollback: 200})
	if got := s.sessionConfigs[sid]; got.Dir != root || got.Scrollback != 200 || got.Name != "/bin/sh" {
		t.Fatalf("reloaded session config = %+v, want dir %q and scrollback 200", got, root)
	}
}

func TestPaneCWDOrderAndTransferRoot(t *testing.T) {
	ws := core.NewWorkspace()
	sid, pid, err := ws.CreateSession("t")
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.SetPaneCWD(pid, "/tmp/osc7"); err != nil {
		t.Fatal(err)
	}
	s := &Server{
		ws:   ws,
		opts: Options{Session: protocol.WorkerSessionConfig{Dir: "/tmp/configured"}},
		sessionConfigs: map[core.SessionID]protocol.WorkerSessionConfig{
			sid: {Dir: "/tmp/configured"},
		},
		explicitSessionConfigs: map[core.SessionID]bool{},
	}
	if got := s.paneCWD(pid); got != "/tmp/osc7" {
		t.Fatalf("paneCWD = %q, want OSC 7 path before configured dir", got)
	}
	if got := s.transferRoot(sid); got != "/tmp/configured" {
		t.Fatalf("transferRoot with configured dir = %q, want /tmp/configured", got)
	}
	s.sessionConfigs[sid] = protocol.WorkerSessionConfig{}
	s.opts.Session.Dir = ""
	if got := s.transferRoot(sid); got != "/tmp/osc7" {
		t.Fatalf("transferRoot fallback = %q, want absolute OSC 7 path", got)
	}
}
