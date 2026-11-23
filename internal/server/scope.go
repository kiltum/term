package server

import (
	"github.com/kiltum/term/internal/core"
	"github.com/kiltum/term/internal/protocol"
)

// Session-scoped authorization helpers. Input and resize are separate
// capabilities (ADR 0021), and every command that names a pane, tab or split
// node must also prove that the target belongs to the client's attached
// session. A capability check alone is not enough: it only says "this client
// may do this to some session".
//
// The errors deliberately use CodeNotController for cross-session access so an
// observer or another session's controller learns nothing beyond "not yours",
// and CodeNotFound for ids that do not exist.

func notAttached() error {
	return &protocol.Error{Code: protocol.CodeNotController, Message: "client is not attached to a session"}
}

func notController() error {
	return &protocol.Error{Code: protocol.CodeNotController, Message: "client is not allowed to do this in this session"}
}

func foreignTarget() error {
	return &protocol.Error{Code: protocol.CodeNotController, Message: "target belongs to another session"}
}

// ensureInput checks that the client may send input to its attached session.
// Observers are read-only; controller, input-only and interactive attachments
// may type (ADR 0021).
func (c *clientConn) ensureInput() error {
	_, coreID, mode := c.attachment()
	if coreID == 0 || !mode.Input() {
		return notController()
	}
	return nil
}

// ensureTransfer checks that the client may use file transfer in its attached
// session: input-capable clients or a transfer-only attachment.
func (c *clientConn) ensureTransfer() error {
	_, coreID, mode := c.attachment()
	if coreID == 0 || !mode.Transfer() {
		return notController()
	}
	return nil
}

// ensureResize checks that the client may resize panes or change topology.
// Several interactive clients may be attached; observers and input-only
// clients may not.
func (c *clientConn) ensureResize() error {
	_, coreID, mode := c.attachment()
	if coreID == 0 || !mode.Resize() {
		return notController()
	}
	return nil
}

// ensurePaneOwned returns the pane when it belongs to this client's session.
func (c *clientConn) ensurePaneOwned(pid protocol.PaneID) (core.PaneInfo, error) {
	sid, coreID, _ := c.attachment()
	if sid == 0 || coreID == 0 {
		return core.PaneInfo{}, notAttached()
	}
	info, ok := c.s.ws.Pane(core.PaneID(pid))
	if !ok {
		return core.PaneInfo{}, core.ErrPaneNotFound
	}
	if info.SessionID != core.SessionID(sid) {
		return core.PaneInfo{}, foreignTarget()
	}
	return info, nil
}

// ensureResizePane requires a resize-capable attachment and pane ownership.
func (c *clientConn) ensureResizePane(pid protocol.PaneID) (core.PaneInfo, error) {
	if err := c.ensureResize(); err != nil {
		return core.PaneInfo{}, err
	}
	return c.ensurePaneOwned(pid)
}

// ensureInputPane requires an input-capable attachment and pane ownership.
func (c *clientConn) ensureInputPane(pid protocol.PaneID) (core.PaneInfo, error) {
	if err := c.ensureInput(); err != nil {
		return core.PaneInfo{}, err
	}
	return c.ensurePaneOwned(pid)
}

// ensureTabOwned returns the tab when it belongs to this client's session.
func (c *clientConn) ensureTabOwned(tid protocol.TabID) (core.TabInfo, error) {
	sid, coreID, _ := c.attachment()
	if sid == 0 || coreID == 0 {
		return core.TabInfo{}, notAttached()
	}
	info, ok := c.s.ws.Tab(core.TabID(tid))
	if !ok {
		return core.TabInfo{}, core.ErrTabNotFound
	}
	if info.SessionID != core.SessionID(sid) {
		return core.TabInfo{}, foreignTarget()
	}
	return info, nil
}

// ensureResizeTab requires a resize-capable attachment and tab ownership.
func (c *clientConn) ensureResizeTab(tid protocol.TabID) (core.TabInfo, error) {
	if err := c.ensureResize(); err != nil {
		return core.TabInfo{}, err
	}
	return c.ensureTabOwned(tid)
}

// ensureResizeNode requires a resize-capable attachment and split-node
// ownership.
func (c *clientConn) ensureResizeNode(nid protocol.NodeID) error {
	if err := c.ensureResize(); err != nil {
		return err
	}
	sid, _, _ := c.attachment()
	nodeSid, ok := c.s.ws.NodeSession(core.NodeID(nid))
	if !ok {
		return core.ErrNodeNotFound
	}
	if nodeSid != core.SessionID(sid) {
		return foreignTarget()
	}
	return nil
}

// ensureResizeSession requires a resize-capable attachment and that the named
// session is the client's attached session.
func (c *clientConn) ensureResizeSession(sid protocol.SessionID) error {
	if err := c.ensureResize(); err != nil {
		return err
	}
	if sid != c.sessionID() {
		return foreignTarget()
	}
	return nil
}
