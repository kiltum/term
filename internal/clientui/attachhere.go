package clientui

import (
	"log/slog"
	"slices"
	"time"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/clientipc"
	"github.com/kiltum/term/internal/protocol"
)

// attachSwitchTimeout leaves room for a remote ssh password/OTP prompt, which
// may wait up to five minutes for the user (see internal/remote).
const attachSwitchTimeout = 6 * time.Minute

// switchRequest asks the window to replace its session. A nil reply is a
// return to the previous session; a non-nil one answers a client request.
type switchRequest struct {
	target    clientipc.Target
	readOnly  bool
	destroy   bool
	returning bool
	connect   connectFunc
	reply     chan clientipc.Response
}

type switchResult struct {
	req           switchRequest
	connect       connectFunc
	conn          coreConn
	attached      *protocol.Attached
	pending       []protocol.Message
	sharedSession bool
	sessionMeta   bool
	deleteOK      bool
	err           error
}

// windowSession is one entry of the window's attach stack.
type windowSession struct {
	session  protocol.SessionID
	connect  connectFunc
	remote   bool
	target   clientipc.Target
	readOnly bool
}

// handleAttachRequest finds the window displaying the source pane and asks it
// to switch. The endpoint runs on its own goroutine, so it never touches
// window state directly.
func (m *windowManager) handleAttachRequest(req clientipc.Request) clientipc.Response {
	if err := req.Check(); err != nil {
		return clientipc.Response{Status: clientipc.StatusError, Error: err.Error()}
	}
	m.mu.Lock()
	states := make([]*clientState, 0, len(m.windows))
	for st := range m.windows {
		states = append(states, st)
	}
	m.mu.Unlock()
	for _, st := range states {
		if st.sourceVisible(req) && st.sourceActive(req.SourcePane) {
			if st.attachNewWindow.Load() {
				return clientipc.Response{Status: clientipc.StatusNotMine}
			}
			return st.requestSwitch(req)
		}
	}
	return clientipc.Response{Status: clientipc.StatusNotMine}
}

func (st *clientState) requestSwitch(req clientipc.Request) clientipc.Response {
	reply := make(chan clientipc.Response, 1)
	msg := switchRequest{
		target:   req.Target,
		readOnly: req.ReadOnly,
		destroy:  req.Destroy,
		reply:    reply,
	}
	select {
	case st.switchCh <- msg:
		st.invalidate()
	case <-st.done:
		return clientipc.Response{Status: clientipc.StatusError, Error: "window closed"}
	case <-time.After(2 * time.Second):
		return clientipc.Response{Status: clientipc.StatusError, Error: "window is busy"}
	}
	select {
	case resp := <-reply:
		return resp
	case <-st.done:
		return clientipc.Response{Status: clientipc.StatusError, Error: "window closed"}
	case <-time.After(attachSwitchTimeout):
		return clientipc.Response{Status: clientipc.StatusError, Error: "attach timed out"}
	}
}

func (st *clientState) sourceVisible(req clientipc.Request) bool {
	if st.closing.Load() {
		return false
	}
	st.identityMu.Lock()
	defer st.identityMu.Unlock()
	return st.identityCore == req.SourceCore &&
		st.identitySession == req.SourceSession && st.identityPanes[req.SourcePane]
}

func (st *clientState) sourceActive(pane protocol.PaneID) bool {
	st.identityMu.Lock()
	defer st.identityMu.Unlock()
	return st.identityActive == pane
}

func (st *clientState) setIdentityCore(core string) {
	st.identityMu.Lock()
	st.identityCore = core
	st.identityMu.Unlock()
}

func (st *clientState) updateIdentity() {
	panes := make(map[protocol.PaneID]bool, len(st.panes))
	for id := range st.panes {
		panes[id] = true
	}
	var active protocol.PaneID
	if st.activeTab >= 0 && st.activeTab < len(st.tabs) && st.tabs[st.activeTab].active != nil {
		active = st.tabs[st.activeTab].active.id
	}
	st.identityMu.Lock()
	st.identitySession = st.session
	st.identityPanes = panes
	st.identityActive = active
	st.identityMu.Unlock()
}

// pollSwitch applies a completed background dial and accepts the next request.
func (st *clientState) pollSwitch() {
	select {
	case res := <-st.switchRes:
		st.switching = false
		if res.err != nil {
			slog.Warn("clientui: in-window attach failed", "err", res.err)
			if res.conn != nil {
				_ = res.conn.Close()
			}
			if res.req.returning {
				st.requestClose()
			} else {
				res.respond(clientipc.Response{Status: clientipc.StatusError, Error: res.err.Error()})
			}
			return
		}
		if res.req.destroy && !res.deleteOK {
			_ = res.conn.Close()
			err := "session-delete was not negotiated"
			if res.req.returning {
				st.requestClose()
			} else {
				res.respond(clientipc.Response{Status: clientipc.StatusError, Error: err})
			}
			return
		}
		st.applySwitch(res)
		res.respond(clientipc.Response{Status: clientipc.StatusOK})
		st.invalidate()
	default:
	}
	select {
	case req := <-st.switchCh:
		if st.switching {
			req.respond(clientipc.Response{Status: clientipc.StatusError, Error: "window is busy"})
			return
		}
		st.startSwitch(req)
	default:
	}
}

// failSwitch reports an immediate error; a return with nowhere to go closes
// the window instead of leaving it on a dead session.
func (st *clientState) failSwitch(req switchRequest, msg string) {
	if req.reply == nil {
		st.requestClose()
		return
	}
	req.respond(clientipc.Response{Status: clientipc.StatusError, Error: msg})
}

func (r switchResult) respond(resp clientipc.Response) {
	if r.req.reply != nil {
		r.req.reply <- resp
	}
}

func (r switchRequest) respond(resp clientipc.Response) {
	if r.reply != nil {
		r.reply <- resp
	}
}

func (st *clientState) startSwitch(req switchRequest) {
	if st.reconnecting {
		st.failSwitch(req, "window is reconnecting")
		return
	}
	if req.target.Session == st.session && !req.returning && sameCoreTarget(req.target, st.remoteCore, st.remoteTarget) {
		if req.destroy && !st.deleteSupported {
			req.respond(clientipc.Response{Status: clientipc.StatusError, Error: "session-delete was not negotiated"})
			return
		}
		if req.destroy {
			st.destroyOnDetach = true
		}
		req.respond(clientipc.Response{Status: clientipc.StatusOK})
		return
	}
	connect := req.connect
	if connect == nil {
		if req.target.Remote {
			if st.connectTarget == nil {
				st.failSwitch(req, "remote attach is not available in this window")
				return
			}
			var err error
			connect, err = st.connectTarget(req.target)
			if err != nil {
				st.failSwitch(req, err.Error())
				return
			}
		} else {
			connect = st.localConnect
		}
	}
	if connect == nil {
		st.failSwitch(req, "no core connection is available")
		return
	}
	st.switching = true
	opts := st.opts
	go func() {
		conn, attached, pending, err := dialAttach(connect, opts, req.target.Session, false, req.readOnly, "")
		res := switchResult{req: req, connect: connect, attached: attached, pending: pending, err: err}
		if conn != nil {
			res.conn = conn
			res.sharedSession = conn.Supports(protocol.FeatureSharedSession) > 0
			res.sessionMeta = conn.Supports(protocol.FeatureSessionMetadata) > 0
			res.deleteOK = conn.Supports(protocol.FeatureSessionDelete) > 0
		}
		select {
		case <-st.done:
			if conn != nil {
				_ = conn.Close()
			}
			return
		default:
		}
		select {
		case st.switchRes <- res:
			st.invalidate()
		case <-st.done:
			if conn != nil {
				_ = conn.Close()
			}
		}
	}()
	st.invalidate()
}

// applySwitch installs a successfully dialed session and detaches the old one.
func (st *clientState) applySwitch(res switchResult) {
	// A session marked for destruction is not a place to return to.
	if !res.req.returning && !st.destroyOnDetach {
		st.stack = append(st.stack, windowSession{
			session: st.session, connect: st.connect, remote: st.remoteCore,
			target: st.remoteTarget, readOnly: st.readOnlyAttach,
		})
	}
	st.deleteCurrentSession()
	st.abandonConnection()
	st.clearView()

	st.conn = res.conn
	st.connect = res.connect
	st.session = res.attached.SessionID
	st.remoteCore = res.req.target.Remote
	if st.remoteCore {
		st.remoteTarget = res.req.target
	} else {
		st.remoteTarget = clientipc.Target{}
	}
	st.setIdentityCore("")
	if !res.req.target.Remote {
		st.setIdentityCore(st.localCorePath)
	}
	st.readOnlyAttach = res.req.readOnly
	st.destroyOnDetach = res.req.destroy
	st.sharedSession = res.sharedSession
	st.attachMode = protocol.AttachController
	if st.sharedSession {
		st.attachMode = protocol.AttachInteractive
	}
	if st.readOnlyAttach {
		st.attachMode = protocol.AttachObserver
	}
	st.sessionMetadata = res.sessionMeta
	st.deleteSupported = res.deleteOK
	st.connDone = make(chan struct{})
	st.in = make(chan protocol.Message, 256)
	st.readErr = make(chan error, 1)
	st.reconnectGaveUp = false
	st.applyTopology(res.attached.Tabs, res.attached.ActiveTab)
	for _, msg := range res.pending {
		st.handleMessage(msg)
	}
	st.startReader(st.invalidate)
	st.send(&protocol.SetQueryBaseline{Baseline: queryBaseline(st.opts)})
}

func (st *clientState) abandonConnection() {
	if st.connDone != nil {
		close(st.connDone)
		st.connDone = nil
	}
	if st.conn != nil {
		_ = st.conn.Close()
	}
	st.conn = nil
}

// clearView drops the displayed session's panes and per-document state.
func (st *clientState) clearView() {
	for _, p := range st.panes {
		p.closeRenderer()
	}
	st.panes = make(map[protocol.PaneID]*paneState)
	st.tabs = nil
	st.activeTab = 0
	st.deferred = nil
	st.tabBar = tabBarCache{}
	st.bgCache = nil
	st.focusNotified = nil
	st.selPane = nil
	st.sessionClosed = false
	st.failed = false
	st.sharedSession = false
	st.viewInit = false
	st.pendingNewTab = false
	st.pendingNewPane = false
	st.newWindowPending = false
	st.newWindowFallback = ""
	st.newWindowDeadline = time.Time{}
	st.updateIdentity()
}

// deleteCurrentSession destroys the displayed session when the attach request
// asked for it. It is best effort: the connection may already be gone.
func (st *clientState) deleteCurrentSession() {
	if !st.destroyOnDetach || st.session == 0 || st.conn == nil || !st.deleteSupported {
		return
	}
	_ = st.conn.Send(&protocol.DeleteSession{SessionID: st.session})
	// Close drops queued messages, so wait until the writer reached the
	// transport before the caller detaches.
	if c, ok := st.conn.(*client.Conn); ok {
		_ = c.Drain(2 * time.Second)
	}
}

// returnToPrevious detaches the current session and reattaches the one the
// window showed before the last in-window attach.
func (st *clientState) returnToPrevious() {
	if st.switching {
		return
	}
	if len(st.stack) == 0 {
		st.requestClose()
		return
	}
	entry := st.stack[len(st.stack)-1]
	st.stack = st.stack[:len(st.stack)-1]
	target := entry.target
	target.Session = entry.session
	target.Remote = entry.remote
	st.startSwitch(switchRequest{
		target:   target,
		readOnly: entry.readOnly, returning: true,
		connect: entry.connect,
	})
}

// sameCoreTarget reports whether target names the core the window is already
// attached to. Session ids are local to a core, so the remote host identity
// must match as well as the numeric id.
func sameCoreTarget(target clientipc.Target, windowRemote bool, current clientipc.Target) bool {
	if target.Remote != windowRemote {
		return false
	}
	if !target.Remote {
		return true
	}
	return target.Host == current.Host &&
		target.Port == current.Port &&
		target.Term == current.Term &&
		target.Config == current.Config &&
		slices.Equal(target.SSHArgs, current.SSHArgs) &&
		slices.Equal(target.SSHEnv, current.SSHEnv)
}
