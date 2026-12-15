package core

import (
	"fmt"
	"math"
)

// HandoffVersion is the current core handoff state schema. The receiving core
// accepts its own version and older ones; new fields are additive.
const HandoffVersion = 1

// HandoffState is the portable workspace state for a graceful core handoff
// (ADR 0020). It carries topology, IDs and pane metadata, but no client
// attachments: clients reconnect and reattach. Terminal contents stay in the
// workers, which are adopted separately.
type HandoffState struct {
	Version uint32 `json:"version"`

	NextSession uint64 `json:"next_session"`
	NextTab     uint64 `json:"next_tab"`
	NextPane    uint64 `json:"next_pane"`
	NextClient  uint64 `json:"next_client"`
	NextNode    uint64 `json:"next_node"`

	Sessions []HandoffSession `json:"sessions"`
	Panes    []HandoffPane    `json:"panes"`
}

// HandoffSession is one session and its tabs.
type HandoffSession struct {
	ID        SessionID    `json:"id"`
	Name      string       `json:"name"`
	ActiveTab TabID        `json:"active_tab"`
	Tabs      []HandoffTab `json:"tabs"`
}

// HandoffTab is one tab's split tree.
type HandoffTab struct {
	ID         TabID        `json:"id"`
	ActivePane PaneID       `json:"active_pane"`
	Root       *HandoffNode `json:"root"`
}

// HandoffNode is one split-tree node. A leaf carries Pane and no children; an
// internal node carries a nonzero NodeID, an orientation, a ratio and both
// children.
type HandoffNode struct {
	NodeID      NodeID       `json:"node_id,omitempty"`
	Orientation Orientation  `json:"orientation,omitempty"`
	Ratio       float64      `json:"ratio,omitempty"`
	Pane        PaneID       `json:"pane,omitempty"`
	First       *HandoffNode `json:"first,omitempty"`
	Second      *HandoffNode `json:"second,omitempty"`
}

// HandoffPane is the core-cached metadata of one pane. The worker still owns
// the terminal state; this only keeps pickers and listings populated until the
// adopted worker reports again.
type HandoffPane struct {
	ID       PaneID    `json:"id"`
	Title    string    `json:"title,omitempty"`
	CWD      string    `json:"cwd,omitempty"`
	State    PaneState `json:"state"`
	ExitCode int       `json:"exit_code,omitempty"`
}

// HandoffState exports the workspace while holding the lock. It is a deep copy
// with no pointers into live state.
func (w *Workspace) HandoffState() HandoffState {
	w.mu.RLock()
	defer w.mu.RUnlock()

	state := HandoffState{
		Version:     HandoffVersion,
		NextSession: w.ids.session,
		NextTab:     w.ids.tab,
		NextPane:    w.ids.pane,
		NextClient:  w.ids.client,
		NextNode:    w.ids.node,
	}
	for _, sid := range w.order {
		s := w.sessions[sid]
		if s == nil {
			continue
		}
		hs := HandoffSession{ID: s.id, Name: s.name, ActiveTab: s.activeTab}
		for _, t := range s.tabs {
			ht := HandoffTab{ID: t.id, ActivePane: t.activePane, Root: exportNode(t.root)}
			hs.Tabs = append(hs.Tabs, ht)
		}
		state.Sessions = append(state.Sessions, hs)
	}
	for _, p := range w.panes {
		state.Panes = append(state.Panes, HandoffPane{
			ID: p.id, Title: p.title, CWD: p.cwd, State: p.state, ExitCode: p.exitCode,
		})
	}
	return state
}

func exportNode(n *node) *HandoffNode {
	if n == nil {
		return nil
	}
	if n.leaf() {
		return &HandoffNode{Pane: n.pane.id}
	}
	return &HandoffNode{
		NodeID:      n.id,
		Orientation: n.orient,
		Ratio:       n.ratio,
		First:       exportNode(n.first),
		Second:      exportNode(n.second),
	}
}

// RestoreHandoff rebuilds a workspace from a handoff state. The result has no
// client attachments; the new core adopts the workers and clients reconnect.
// Topology and ID continuity are preserved so scripts and pickers keep their
// ids.
func RestoreHandoff(state HandoffState) (*Workspace, error) {
	if state.Version == 0 || state.Version > HandoffVersion {
		return nil, fmt.Errorf("core: handoff state version %d is not supported", state.Version)
	}
	w := NewWorkspace()
	w.ids = idAllocator{
		session: state.NextSession,
		tab:     state.NextTab,
		pane:    state.NextPane,
		client:  state.NextClient,
		node:    state.NextNode,
	}
	panes := make(map[PaneID]HandoffPane, len(state.Panes))
	for _, p := range state.Panes {
		if p.ID == 0 || p.ID > PaneID(state.NextPane) {
			return nil, fmt.Errorf("core: handoff pane id %d is out of range", p.ID)
		}
		if _, dup := panes[p.ID]; dup {
			return nil, fmt.Errorf("core: handoff pane %d is duplicated", p.ID)
		}
		panes[p.ID] = p
	}
	seenTabs := make(map[TabID]bool)
	seenNodes := make(map[NodeID]bool)
	usedPanes := make(map[PaneID]bool)

	for _, hs := range state.Sessions {
		if hs.ID == 0 || hs.ID > SessionID(state.NextSession) {
			return nil, fmt.Errorf("core: handoff session id %d is out of range", hs.ID)
		}
		if _, dup := w.sessions[hs.ID]; dup {
			return nil, fmt.Errorf("core: handoff session %d is duplicated", hs.ID)
		}
		s := &session{id: hs.ID, name: hs.Name, activeTab: hs.ActiveTab}
		if len(hs.Tabs) == 0 {
			return nil, fmt.Errorf("core: handoff session %d has no tabs", hs.ID)
		}
		for _, ht := range hs.Tabs {
			if ht.ID == 0 || ht.ID > TabID(state.NextTab) || seenTabs[ht.ID] {
				return nil, fmt.Errorf("core: handoff tab id %d is invalid or duplicated", ht.ID)
			}
			seenTabs[ht.ID] = true
			t := &tab{id: ht.ID, session: s}
			root, err := w.restoreNode(ht.Root, t, panes, seenNodes, usedPanes, NodeID(state.NextNode))
			if err != nil {
				return nil, fmt.Errorf("core: session %d tab %d: %w", hs.ID, ht.ID, err)
			}
			t.root = root
			t.activePane = ht.ActivePane
			if _, ok := w.panes[ht.ActivePane]; !ok || w.panes[ht.ActivePane].tab != t {
				t.activePane = t.firstPanePreferLive()
			}
			s.tabs = append(s.tabs, t)
			w.tabs[t.id] = t
		}
		s.activeTab = s.tabs[0].id
		for _, t := range s.tabs {
			if t.id == hs.ActiveTab {
				s.activeTab = t.id
				break
			}
		}
		w.sessions[s.id] = s
		w.order = append(w.order, s.id)
	}
	for _, p := range panes {
		if !usedPanes[p.ID] {
			return nil, fmt.Errorf("core: handoff pane %d is not in any tab", p.ID)
		}
	}
	return w, nil
}

func (w *Workspace) restoreNode(n *HandoffNode, t *tab, panes map[PaneID]HandoffPane, nodes map[NodeID]bool, used map[PaneID]bool, maxNode NodeID) (*node, error) {
	if n == nil {
		return nil, fmt.Errorf("empty split node")
	}
	if n.Pane != 0 {
		if n.First != nil || n.Second != nil {
			return nil, fmt.Errorf("pane leaf %d has children", n.Pane)
		}
		meta, ok := panes[n.Pane]
		if !ok {
			return nil, fmt.Errorf("unknown pane %d", n.Pane)
		}
		if used[n.Pane] {
			return nil, fmt.Errorf("pane %d appears twice", n.Pane)
		}
		used[n.Pane] = true
		p := &pane{id: meta.ID, tab: t, title: meta.Title, cwd: meta.CWD, state: meta.State, exitCode: meta.ExitCode}
		leaf := &node{pane: p}
		p.node = leaf
		w.panes[p.id] = p
		return leaf, nil
	}
	if n.NodeID == 0 || n.NodeID > maxNode || n.First == nil || n.Second == nil {
		return nil, fmt.Errorf("split node is missing an id, out of range, or missing a child")
	}
	if nodes[n.NodeID] {
		return nil, fmt.Errorf("split node %d appears twice", n.NodeID)
	}
	if n.Orientation != Horizontal && n.Orientation != Vertical {
		return nil, fmt.Errorf("split node %d has invalid orientation", n.NodeID)
	}
	nodes[n.NodeID] = true
	ratio := n.Ratio
	if math.IsNaN(ratio) || math.IsInf(ratio, 0) {
		return nil, fmt.Errorf("split node %d has invalid ratio", n.NodeID)
	}
	if ratio < MinRatio {
		ratio = MinRatio
	}
	if ratio > MaxRatio {
		ratio = MaxRatio
	}
	first, err := w.restoreNode(n.First, t, panes, nodes, used, maxNode)
	if err != nil {
		return nil, err
	}
	second, err := w.restoreNode(n.Second, t, panes, nodes, used, maxNode)
	if err != nil {
		return nil, err
	}
	split := &node{id: n.NodeID, orient: n.Orientation, ratio: ratio, first: first, second: second}
	w.nodes[n.NodeID] = split
	return split, nil
}
