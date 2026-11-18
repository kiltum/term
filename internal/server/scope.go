package server

import (
	"github.com/kiltum/term/internal/core"
	"github.com/kiltum/term/internal/protocol"
)

// Session-scoped authorization helpers. The protocol's one-controller rule and
// observer read-only rule apply per session, so every command that names a
// pane, tab or split node must also prove that the target belongs to the
// client's attached session. ensureController alone is not enough: it only says
// "this client controls some session".
//
// The errors deliberately use CodeNotController for cross-session access so an
// observer or another session's controller learns nothing beyond "not yours",
// and CodeNotFound for ids that do not exist.

func notAttached() error {
	return &protocol.Error{Code: protocol.CodeNotController, Message: "client is not attached to a session"}
}

func notController() error {
	return &protocol.Error{Code: protocol.CodeNotController, Message: "client is not the session controller"}
}

func foreignTarget() error {
	return &protocol.Error{Code: protocol.CodeNotController, Message: "target belongs to another session"}
}

// ensureController checks that the client is the controller of its attached
// session. It does not scope target ids; use the helpers below for that.
func (c *clientConn) ensureController() error {
	_, coreID, mode := c.attachment()
	if coreID == 0 || mode != protocol.AttachController {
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

// ensureControllerPane requires controller mode and pane ownership.
func (c *clientConn) ensureControllerPane(pid protocol.PaneID) (core.PaneInfo, error) {
	if err := c.ensureController(); err != nil {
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

// ensureControllerTab requires controller mode and tab ownership.
func (c *clientConn) ensureControllerTab(tid protocol.TabID) (core.TabInfo, error) {
	if err := c.ensureController(); err != nil {
		return core.TabInfo{}, err
	}
	return c.ensureTabOwned(tid)
}

// ensureControllerNode requires controller mode and split-node ownership.
func (c *clientConn) ensureControllerNode(nid protocol.NodeID) error {
	if err := c.ensureController(); err != nil {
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

// ensureControllerSession requires controller mode and that the named session
// is the client's attached session.
func (c *clientConn) ensureControllerSession(sid protocol.SessionID) error {
	if err := c.ensureController(); err != nil {
		return err
	}
	if sid != c.sessionID() {
		return foreignTarget()
	}
	return nil
}
