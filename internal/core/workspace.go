package core

import (
	"fmt"
	"math"
	"sync"
)

// Workspace is the in-memory core workspace: all sessions, their topology and
// client attachments. It is safe for concurrent use by protocol handlers and
// is created with NewWorkspace. The zero value is not usable.
type Workspace struct {
	mu sync.RWMutex

	ids idAllocator

	sessions map[SessionID]*session
	order    []SessionID
	tabs     map[TabID]*tab
	panes    map[PaneID]*pane
	clients  map[ClientID]*client
	nodes    map[NodeID]*node
}

// session is one named workspace.
type session struct {
	id         SessionID
	name       string
	tabs       []*tab
	activeTab  TabID
	controller ClientID
	clients    []*client
}

// pane is one terminal pane.
type pane struct {
	id       PaneID
	tab      *tab
	node     *node
	title    string
	cwd      string
	state    PaneState
	exitCode int
}

// client is one attached UI client.
type client struct {
	id      ClientID
	session *session
	name    string
	mode    AttachMode
}

// NewWorkspace returns an empty workspace. Each workspace is one core epoch:
// IDs start at one and are never reused inside it.
func NewWorkspace() *Workspace {
	return &Workspace{
		sessions: make(map[SessionID]*session),
		tabs:     make(map[TabID]*tab),
		panes:    make(map[PaneID]*pane),
		clients:  make(map[ClientID]*client),
		nodes:    make(map[NodeID]*node),
	}
}

// CreateSession creates a named session with one active tab and one starting
// pane. It returns the new session and pane IDs.
func (w *Workspace) CreateSession(name string) (SessionID, PaneID, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	sid, err := w.ids.nextSession()
	if err != nil {
		return 0, 0, fmt.Errorf("core: create session: %w", err)
	}
	tid, err := w.ids.nextTab()
	if err != nil {
		return 0, 0, fmt.Errorf("core: create session: %w", err)
	}
	pid, err := w.ids.nextPane()
	if err != nil {
		return 0, 0, fmt.Errorf("core: create session: %w", err)
	}

	s := &session{id: sid, name: name, activeTab: tid}
	t := &tab{id: tid, session: s, activePane: pid}
	p := &pane{id: pid, tab: t, state: PaneStarting}
	leaf := &node{pane: p}

	p.node = leaf
	t.root = leaf
	s.tabs = []*tab{t}

	w.sessions[sid] = s
	w.order = append(w.order, sid)
	w.tabs[tid] = t
	w.panes[pid] = p
	return sid, pid, nil
}

// CreateTab adds a tab with one starting pane to a session and makes it the
// active tab. It returns the new tab and pane IDs.
func (w *Workspace) CreateTab(sessionID SessionID) (TabID, PaneID, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	s, ok := w.sessions[sessionID]
	if !ok {
		return 0, 0, fmt.Errorf("core: create tab in session %d: %w", sessionID, ErrSessionNotFound)
	}
	tid, err := w.ids.nextTab()
	if err != nil {
		return 0, 0, fmt.Errorf("core: create tab in session %d: %w", sessionID, err)
	}
	pid, err := w.ids.nextPane()
	if err != nil {
		return 0, 0, fmt.Errorf("core: create tab in session %d: %w", sessionID, err)
	}

	t := &tab{id: tid, session: s, activePane: pid}
	p := &pane{id: pid, tab: t, state: PaneStarting}
	leaf := &node{pane: p}
	p.node = leaf
	t.root = leaf

	s.tabs = append(s.tabs, t)
	s.activeTab = tid
	w.tabs[tid] = t
	w.panes[pid] = p
	return tid, pid, nil
}

// SplitPane splits an existing pane to the right or down. The original pane
// keeps its ID and becomes the first child; the new pane starts live and
// becomes the tab's active pane. It returns the new pane and split node IDs.
func (w *Workspace) SplitPane(paneID PaneID, dir SplitDirection) (PaneID, NodeID, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if dir != SplitRight && dir != SplitDown {
		return 0, 0, fmt.Errorf("core: split pane %d: %w", paneID, ErrInvalidSplitDirection)
	}
	p, ok := w.panes[paneID]
	if !ok {
		return 0, 0, fmt.Errorf("core: split pane %d: %w", paneID, ErrPaneNotFound)
	}

	nid, err := w.ids.nextNode()
	if err != nil {
		return 0, 0, fmt.Errorf("core: split pane %d: %w", paneID, err)
	}
	newID, err := w.ids.nextPane()
	if err != nil {
		return 0, 0, fmt.Errorf("core: split pane %d: %w", paneID, err)
	}

	t := p.tab
	newPane := &pane{id: newID, tab: t, state: PaneStarting}
	newLeaf := &node{pane: newPane}
	oldLeaf := &node{pane: p}
	split := &node{
		id:     nid,
		orient: dir.Orientation(),
		ratio:  DefaultRatio,
		first:  oldLeaf,
		second: newLeaf,
	}
	if !replaceNode(t, p.node, split) {
		return 0, 0, fmt.Errorf("core: split pane %d: %w", paneID, ErrPaneNotFound)
	}

	p.node = oldLeaf
	newPane.node = newLeaf
	w.nodes[nid] = split
	w.panes[newID] = newPane
	t.activePane = newID
	t.session.activeTab = t.id
	return newID, nid, nil
}

// ClosePane removes a pane and its PTY. Empty tabs and sessions with no live
// panes are removed automatically. It reports whether the pane's session was
// removed as a result.
func (w *Workspace) ClosePane(paneID PaneID) (sessionClosed bool, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	p, ok := w.panes[paneID]
	if !ok {
		return false, fmt.Errorf("core: close pane %d: %w", paneID, ErrPaneNotFound)
	}
	return w.closePaneLocked(p)
}

// CloseTab removes a tab and all its panes. The next tab becomes active when
// the closed tab was active. It reports whether the tab's session was removed
// as a result.
func (w *Workspace) CloseTab(tabID TabID) (sessionClosed bool, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	t, ok := w.tabs[tabID]
	if !ok {
		return false, fmt.Errorf("core: close tab %d: %w", tabID, ErrTabNotFound)
	}
	return w.closeTabLocked(t), nil
}

// CloseSession removes a session, all its panes and all its client
// attachments.
func (w *Workspace) CloseSession(sessionID SessionID) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	s, ok := w.sessions[sessionID]
	if !ok {
		return fmt.Errorf("core: close session %d: %w", sessionID, ErrSessionNotFound)
	}
	w.closeSessionLocked(s)
	return nil
}

// ReapDeadPanes removes every exited or crashed pane. Tabs that become empty
// and sessions with no live panes are removed as a side effect. It returns the
// number of panes closed individually and the number of sessions removed;
// panes dropped with a removed session are not counted individually.
func (w *Workspace) ReapDeadPanes() (panes, sessions int) {
	w.mu.Lock()
	defer w.mu.Unlock()

	dead := make([]PaneID, 0, len(w.panes))
	for _, sid := range w.order {
		s := w.sessions[sid]
		if s == nil {
			continue
		}
		for _, t := range s.tabs {
			t.walk(func(n *node) {
				if n.pane != nil && !n.pane.state.Live() {
					dead = append(dead, n.pane.id)
				}
			})
		}
	}

	for _, id := range dead {
		p, ok := w.panes[id]
		if !ok {
			continue
		}
		closed, err := w.closePaneLocked(p)
		if err != nil {
			continue
		}
		panes++
		if closed {
			sessions++
		}
	}
	return panes, sessions
}

// SetRatio updates an internal split node. Finite values outside
// [MinRatio, MaxRatio] are clamped; NaN and infinities are rejected. Leaf nodes
// have no NodeID and cannot be addressed.
func (w *Workspace) SetRatio(nodeID NodeID, ratio float64) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	n, ok := w.nodes[nodeID]
	if !ok {
		return fmt.Errorf("core: set ratio for node %d: %w", nodeID, ErrNodeNotFound)
	}
	if math.IsNaN(ratio) || math.IsInf(ratio, 0) {
		return fmt.Errorf("core: set ratio for node %d: %v: %w", nodeID, ratio, ErrInvalidRatio)
	}
	ratio = math.Max(MinRatio, math.Min(MaxRatio, ratio))
	n.ratio = ratio
	return nil
}

// SetActivePane makes a pane its tab's active pane and its tab the session's
// active tab.
func (w *Workspace) SetActivePane(paneID PaneID) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	p, ok := w.panes[paneID]
	if !ok {
		return fmt.Errorf("core: set active pane %d: %w", paneID, ErrPaneNotFound)
	}
	p.tab.activePane = p.id
	p.tab.session.activeTab = p.tab.id
	return nil
}

// SetActiveTab makes a tab the active tab of its session.
func (w *Workspace) SetActiveTab(tabID TabID) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	t, ok := w.tabs[tabID]
	if !ok {
		return fmt.Errorf("core: set active tab %d: %w", tabID, ErrTabNotFound)
	}
	t.session.activeTab = t.id
	return nil
}

// SetPaneTitle updates the display title the core associates with a pane. It
// does not parse terminal output; callers forward title events here.
func (w *Workspace) SetPaneTitle(paneID PaneID, title string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	p, ok := w.panes[paneID]
	if !ok {
		return fmt.Errorf("core: set pane title %d: %w", paneID, ErrPaneNotFound)
	}
	p.title = title
	return nil
}

// SetPaneCWD updates the working directory the core associates with a pane. It
// does not parse terminal output; callers forward OSC 7 events or pane state
// here.
func (w *Workspace) SetPaneCWD(paneID PaneID, cwd string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	p, ok := w.panes[paneID]
	if !ok {
		return fmt.Errorf("core: set pane cwd %d: %w", paneID, ErrPaneNotFound)
	}
	p.cwd = cwd
	return nil
}

// SetSessionName renames a session.
func (w *Workspace) SetSessionName(sessionID SessionID, name string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	s, ok := w.sessions[sessionID]
	if !ok {
		return fmt.Errorf("core: set session name %d: %w", sessionID, ErrSessionNotFound)
	}
	s.name = name
	return nil
}

// MarkPaneRunning records that a pane's worker is ready. A running pane is
// idempotent; an exited or crashed pane cannot become running again.
func (w *Workspace) MarkPaneRunning(paneID PaneID) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	p, ok := w.panes[paneID]
	if !ok {
		return fmt.Errorf("core: mark pane running %d: %w", paneID, ErrPaneNotFound)
	}
	switch p.state {
	case PaneStarting:
		p.state = PaneRunning
	case PaneRunning:
		// Already running; keep the transition idempotent.
	case PaneExited, PaneCrashed:
		return fmt.Errorf("core: mark pane running %d: %s: %w", paneID, p.state, ErrPaneNotLive)
	}
	return nil
}

// MarkPaneExited records a clean child exit and its exit code. The pane stays
// in the topology until it is closed or reaped.
func (w *Workspace) MarkPaneExited(paneID PaneID, exitCode int) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	p, ok := w.panes[paneID]
	if !ok {
		return fmt.Errorf("core: mark pane exited %d: %w", paneID, ErrPaneNotFound)
	}
	if !p.state.Live() {
		return fmt.Errorf("core: mark pane exited %d: %s: %w", paneID, p.state, ErrPaneNotLive)
	}
	p.state = PaneExited
	p.exitCode = exitCode
	return nil
}

// MarkPaneCrashed records an unexpected worker or connection failure. The pane
// stays in the topology until it is closed or reaped.
func (w *Workspace) MarkPaneCrashed(paneID PaneID, exitCode int) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	p, ok := w.panes[paneID]
	if !ok {
		return fmt.Errorf("core: mark pane crashed %d: %w", paneID, ErrPaneNotFound)
	}
	if !p.state.Live() {
		return fmt.Errorf("core: mark pane crashed %d: %s: %w", paneID, p.state, ErrPaneNotLive)
	}
	p.state = PaneCrashed
	p.exitCode = exitCode
	return nil
}

// AttachClient attaches a client to a session and returns its new ID. Legacy
// controllers (mode AttachController) remain exclusive; shared-session modes
// (AttachInput, AttachInteractive) may be attached alongside others. The
// session's controller field names the primary resize client used for query
// baselines and summaries; additional interactive clients keep their own mode.
func (w *Workspace) AttachClient(sessionID SessionID, name string, mode AttachMode) (ClientID, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !mode.Valid() {
		return 0, fmt.Errorf("core: attach client to session %d: %w", sessionID, ErrInvalidAttachMode)
	}
	s, ok := w.sessions[sessionID]
	if !ok {
		return 0, fmt.Errorf("core: attach client to session %d: %w", sessionID, ErrSessionNotFound)
	}
	if mode == AttachController && s.controller != 0 {
		return 0, fmt.Errorf("core: attach controller to session %d: %w", sessionID, ErrControllerExists)
	}
	id, err := w.ids.nextClient()
	if err != nil {
		return 0, fmt.Errorf("core: attach client to session %d: %w", sessionID, err)
	}

	c := &client{id: id, session: s, name: name, mode: mode}
	s.clients = append(s.clients, c)
	w.clients[id] = c
	if mode.Resize() && s.controller == 0 {
		s.controller = id
	}
	return id, nil
}

// DetachClient removes a client attachment. Detaching never kills a pane or
// ends a session, and detaching the controller does not promote an observer.
func (w *Workspace) DetachClient(clientID ClientID) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	c, ok := w.clients[clientID]
	if !ok {
		return fmt.Errorf("core: detach client %d: %w", clientID, ErrClientNotFound)
	}
	s := c.session
	for i, candidate := range s.clients {
		if candidate == c {
			s.clients = append(s.clients[:i], s.clients[i+1:]...)
			break
		}
	}
	if s.controller == c.id {
		s.controller = 0
		// Shared sessions may have other resize-capable clients; the primary
		// moves to one of them. Observers are never promoted implicitly.
		for _, other := range s.clients {
			if other.mode.Resize() {
				s.controller = other.id
				break
			}
		}
	}
	delete(w.clients, c.id)
	c.session = nil
	return nil
}

// SetController promotes an attached client to controller. The previous
// controller, if any, becomes an observer.
func (w *Workspace) SetController(sessionID SessionID, clientID ClientID) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	s, ok := w.sessions[sessionID]
	if !ok {
		return fmt.Errorf("core: set controller for session %d: %w", sessionID, ErrSessionNotFound)
	}
	c, ok := w.clients[clientID]
	if !ok {
		return fmt.Errorf("core: set controller for session %d: %w", sessionID, ErrClientNotFound)
	}
	if c.session != s {
		return fmt.Errorf("core: set controller for session %d: client %d: %w", sessionID, clientID, ErrClientNotAttached)
	}
	if s.controller == clientID {
		return nil
	}
	if previous := w.clients[s.controller]; previous != nil {
		previous.mode = AttachObserver
	}
	c.mode = AttachController
	s.controller = clientID
	return nil
}

// ClearController removes the session's controller role. The client stays
// attached as an observer and no observer is promoted.
func (w *Workspace) ClearController(sessionID SessionID) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	s, ok := w.sessions[sessionID]
	if !ok {
		return fmt.Errorf("core: clear controller for session %d: %w", sessionID, ErrSessionNotFound)
	}
	if previous := w.clients[s.controller]; previous != nil {
		previous.mode = AttachObserver
	}
	s.controller = 0
	return nil
}

// HasSessions reports whether the workspace still has at least one session.
// When it returns false the core may exit.
func (w *Workspace) HasSessions() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return len(w.sessions) > 0
}

// Empty reports whether the workspace has no sessions. It is the condition
// for shutting the core down.
func (w *Workspace) Empty() bool { return !w.HasSessions() }

// SessionCount returns the number of sessions.
func (w *Workspace) SessionCount() int {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return len(w.sessions)
}

// LivePaneCount returns the number of starting or running panes in a session.
func (w *Workspace) LivePaneCount(sessionID SessionID) (int, error) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	s, ok := w.sessions[sessionID]
	if !ok {
		return 0, fmt.Errorf("core: live pane count %d: %w", sessionID, ErrSessionNotFound)
	}
	return s.livePanes(), nil
}

// Sessions returns snapshots of every session in creation order.
func (w *Workspace) Sessions() []SessionInfo {
	w.mu.RLock()
	defer w.mu.RUnlock()

	infos := make([]SessionInfo, 0, len(w.order))
	for _, id := range w.order {
		s, ok := w.sessions[id]
		if !ok {
			continue
		}
		infos = append(infos, w.sessionInfoLocked(s))
	}
	return infos
}

// Session returns a snapshot of one session.
func (w *Workspace) Session(sessionID SessionID) (SessionInfo, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	s, ok := w.sessions[sessionID]
	if !ok {
		return SessionInfo{}, false
	}
	return w.sessionInfoLocked(s), true
}

// Tab returns a snapshot of one tab.
func (w *Workspace) Tab(tabID TabID) (TabInfo, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	t, ok := w.tabs[tabID]
	if !ok {
		return TabInfo{}, false
	}
	return tabInfoLocked(t), true
}

// Pane returns a snapshot of one pane.
func (w *Workspace) Pane(paneID PaneID) (PaneInfo, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	p, ok := w.panes[paneID]
	if !ok {
		return PaneInfo{}, false
	}
	return paneInfoLocked(p), true
}

// NodeSession returns the session that owns a split node.
func (w *Workspace) NodeSession(nodeID NodeID) (SessionID, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	n, ok := w.nodes[nodeID]
	if !ok {
		return 0, false
	}
	for _, s := range w.sessions {
		for _, t := range s.tabs {
			found := false
			t.walk(func(candidate *node) {
				if candidate == n {
					found = true
				}
			})
			if found {
				return s.id, true
			}
		}
	}
	return 0, false
}

// Client returns a snapshot of one attached client.
func (w *Workspace) Client(clientID ClientID) (ClientInfo, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	c, ok := w.clients[clientID]
	if !ok {
		return ClientInfo{}, false
	}
	return clientInfoLocked(c), true
}

// livePanes counts the session's starting and running panes.
func (s *session) livePanes() int {
	live := 0
	for _, t := range s.tabs {
		t.walk(func(n *node) {
			if n.pane != nil && n.pane.state.Live() {
				live++
			}
		})
	}
	return live
}

// closePaneLocked removes a pane while the workspace lock is held. It reports
// whether the session was removed.
func (w *Workspace) closePaneLocked(p *pane) (bool, error) {
	t := p.tab
	if t.root == p.node {
		// The pane is the tab's only leaf.
		return w.closeTabLocked(t), nil
	}

	removedParent := t.removeLeaf(p.node)
	if removedParent == nil {
		return false, fmt.Errorf("core: close pane %d: %w", p.id, ErrPaneNotFound)
	}
	delete(w.nodes, removedParent.id)
	delete(w.panes, p.id)
	p.node = nil
	p.tab = nil

	if t.activePane == p.id {
		t.activePane = t.firstPanePreferLive()
	}
	if t.session.livePanes() == 0 {
		w.closeSessionLocked(t.session)
		return true, nil
	}
	return false, nil
}

// closeTabLocked removes a tab and its panes while the workspace lock is held.
// It reports whether the session was removed.
func (w *Workspace) closeTabLocked(t *tab) bool {
	s := t.session
	index := -1
	for i, candidate := range s.tabs {
		if candidate == t {
			index = i
			break
		}
	}

	w.destroyTabLocked(t)
	if index >= 0 {
		s.tabs = append(s.tabs[:index], s.tabs[index+1:]...)
	}

	if len(s.tabs) == 0 || s.livePanes() == 0 {
		w.closeSessionLocked(s)
		return true
	}
	if s.activeTab == t.id {
		next := index
		if next < 0 {
			next = 0
		}
		if next >= len(s.tabs) {
			next = len(s.tabs) - 1
		}
		s.activeTab = s.tabs[next].id
	}
	return false
}

// closeSessionLocked removes a session, its panes and its client attachments.
func (w *Workspace) closeSessionLocked(s *session) {
	for _, t := range s.tabs {
		w.destroyTabLocked(t)
	}
	for _, c := range s.clients {
		delete(w.clients, c.id)
		c.session = nil
	}
	s.tabs = nil
	s.clients = nil
	s.controller = 0
	s.activeTab = 0

	delete(w.sessions, s.id)
	for i, id := range w.order {
		if id == s.id {
			w.order = append(w.order[:i], w.order[i+1:]...)
			break
		}
	}
}

// destroyTabLocked removes a tab's panes and split nodes from the indexes.
func (w *Workspace) destroyTabLocked(t *tab) {
	t.walk(func(n *node) {
		if n.pane != nil {
			n.pane.node = nil
			n.pane.tab = nil
			delete(w.panes, n.pane.id)
			return
		}
		delete(w.nodes, n.id)
	})
	t.root = nil
	delete(w.tabs, t.id)
}

// sessionInfoLocked builds a session snapshot while the workspace lock is held.
func (w *Workspace) sessionInfoLocked(s *session) SessionInfo {
	info := SessionInfo{
		ID:         s.id,
		Name:       s.name,
		ActiveTab:  s.activeTab,
		Controller: s.controller,
		Tabs:       make([]TabInfo, 0, len(s.tabs)),
		Clients:    make([]ClientInfo, 0, len(s.clients)),
	}
	for _, t := range s.tabs {
		info.Tabs = append(info.Tabs, tabInfoLocked(t))
		t.walk(func(n *node) {
			if n.pane == nil {
				return
			}
			info.Panes++
			if n.pane.state.Live() {
				info.LivePanes++
			}
		})
	}
	for _, c := range s.clients {
		info.Clients = append(info.Clients, clientInfoLocked(c))
	}
	info.ActivePane, info.Title, info.CWD = activePaneLocked(s)
	return info
}

// activePaneLocked returns the active pane of the session's active tab and its
// display metadata. It falls back to the first pane in tab order so a session
// with an unset active pane still reports something useful.
func activePaneLocked(s *session) (PaneID, string, string) {
	for _, t := range s.tabs {
		if t.id != s.activeTab {
			continue
		}
		var active *pane
		t.walk(func(n *node) {
			if n.pane != nil && n.pane.id == t.activePane {
				active = n.pane
			}
		})
		if active != nil {
			return active.id, active.title, active.cwd
		}
		break
	}
	for _, t := range s.tabs {
		var first *pane
		t.walk(func(n *node) {
			if first == nil && n.pane != nil {
				first = n.pane
			}
		})
		if first != nil {
			return first.id, first.title, first.cwd
		}
	}
	return 0, "", ""
}

func tabInfoLocked(t *tab) TabInfo {
	return TabInfo{
		ID:         t.id,
		SessionID:  t.session.id,
		ActivePane: t.activePane,
		Root:       layoutOf(t.root),
	}
}

func paneInfoLocked(p *pane) PaneInfo {
	info := PaneInfo{
		ID:       p.id,
		Title:    p.title,
		CWD:      p.cwd,
		State:    p.state,
		ExitCode: p.exitCode,
	}
	if p.tab != nil {
		info.SessionID = p.tab.session.id
		info.TabID = p.tab.id
	}
	return info
}

func clientInfoLocked(c *client) ClientInfo {
	return ClientInfo{
		ID:        c.id,
		SessionID: c.session.id,
		Name:      c.name,
		Mode:      c.mode,
	}
}
