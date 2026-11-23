package core

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestHandoffRoundTrip pins the workspace half of ADR 0020: topology, ids,
// ratios, names and pane metadata survive the JSON envelope, and the restored
// workspace continues the same id sequence.
func TestHandoffRoundTrip(t *testing.T) {
	w := NewWorkspace()
	sid, pid := mustCreateSession(t, w, "work")
	p2, n1, err := w.SplitPane(pid, SplitRight)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.SplitPane(p2, SplitDown); err != nil {
		t.Fatal(err)
	}
	tid, _, err := w.CreateTab(sid)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.SetRatio(n1, 0.6); err != nil {
		t.Fatal(err)
	}
	if err := w.SetActiveTab(tid); err != nil {
		t.Fatal(err)
	}
	if err := w.SetPaneTitle(pid, "shell"); err != nil {
		t.Fatal(err)
	}
	if err := w.SetPaneCWD(pid, "/tmp/work"); err != nil {
		t.Fatal(err)
	}

	state := w.HandoffState()
	blob, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	var decoded HandoffState
	if err := json.Unmarshal(blob, &decoded); err != nil {
		t.Fatal(err)
	}
	restored, err := RestoreHandoff(decoded)
	if err != nil {
		t.Fatal(err)
	}

	before := mustSession(t, w, sid)
	after := mustSession(t, restored, sid)
	if before.Name != after.Name || before.ActiveTab != after.ActiveTab || before.Controller != 0 {
		t.Fatalf("session after restore = %+v, want name %q active %d no controller", after, before.Name, before.ActiveTab)
	}
	if !reflect.DeepEqual(before.Tabs, after.Tabs) {
		t.Fatalf("tabs differ after restore:\n%+v\n%+v", before.Tabs, after.Tabs)
	}
	pane := mustPane(t, restored, pid)
	if pane.Title != "shell" || pane.CWD != "/tmp/work" {
		t.Fatalf("pane metadata = %+v, want title/cwd preserved", pane)
	}

	// The next pane continues after the old counter, not from zero.
	_, next, err := restored.CreateTab(sid)
	if err != nil {
		t.Fatal(err)
	}
	if next <= pid {
		t.Fatalf("new pane id %d, want greater than %d", next, pid)
	}
}

func TestRestoreHandoffRejectsBadState(t *testing.T) {
	cases := []HandoffState{
		{Version: 99},
		{Version: 1, NextSession: 1, NextTab: 1, NextPane: 1, Sessions: []HandoffSession{{ID: 1, Tabs: []HandoffTab{{ID: 1, Root: &HandoffNode{Pane: 9}}}}}},
		{Version: 1, NextSession: 1, NextTab: 1, NextPane: 1, Sessions: []HandoffSession{{ID: 1, Tabs: []HandoffTab{{ID: 1, Root: &HandoffNode{NodeID: 1}}}}}},
	}
	for i, state := range cases {
		if _, err := RestoreHandoff(state); err == nil {
			t.Fatalf("case %d: RestoreHandoff accepted a bad state", i)
		}
	}
}
