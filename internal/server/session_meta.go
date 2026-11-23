package server

import (
	"strings"
	"time"

	"github.com/kiltum/term/internal/core"
	"github.com/kiltum/term/internal/cwd"
	"github.com/kiltum/term/internal/policy"
	"github.com/kiltum/term/internal/protocol"
)

// Session metadata and preview handling for the "session-metadata" feature.
// The core caches the active pane's title and working directory, asks workers
// for bounded preview samples, and never parses terminal output itself.
const (
	// metaTitleRunes bounds a displayed title.
	metaTitleRunes = 256
	// metaCWDRunes bounds a displayed working directory.
	metaCWDRunes = 512
	// metaNameRunes bounds a session display name.
	metaNameRunes = 128
	// previewTimeout bounds how long a listing waits for worker previews.
	previewTimeout = 250 * time.Millisecond
)

// previewWait is one outstanding preview request. The reply arrives on ch from
// the worker's read loop.
type previewWait struct {
	ch chan *protocol.WorkerPreview
}

// paneMeta is the last raw title/cwd reported for a pane.
type paneMeta struct {
	title string
	cwd   string
}

// cachePaneMeta stores the title and working directory a worker reported. The
// core treats them as opaque session metadata: workers own their content, and
// listing is the only consumer. Unchanged state frames skip sanitization and
// the workspace lock.
func (s *Server) cachePaneMeta(pane core.PaneID, state protocol.PaneState) {
	display := displayCWD(state.CWD)
	s.mu.Lock()
	last, known := s.paneMeta[pane]
	if known && last.title == state.Title && last.cwd == state.CWD {
		s.cwdText[pane] = display
		s.mu.Unlock()
		return
	}
	s.paneMeta[pane] = paneMeta{title: state.Title, cwd: state.CWD}
	s.cwdText[pane] = display
	s.mu.Unlock()
	_ = s.ws.SetPaneTitle(pane, displayText(state.Title, metaTitleRunes))
	_ = s.ws.SetPaneCWD(pane, normalizeCWD(state.CWD))
}

// cachePaneEvent stores metadata carried by a title or cwd event.
func (s *Server) cachePaneEvent(pane core.PaneID, ev protocol.PaneEvent) {
	switch ev.Kind { //nolint:exhaustive // only title and cwd carry identification metadata
	case protocol.EventTitle:
		s.mu.Lock()
		delete(s.paneMeta, pane)
		s.mu.Unlock()
		_ = s.ws.SetPaneTitle(pane, displayText(ev.Text, metaTitleRunes))
	case protocol.EventCWD:
		display := displayCWD(ev.Text)
		s.mu.Lock()
		delete(s.paneMeta, pane)
		s.cwdText[pane] = display
		s.mu.Unlock()
		_ = s.ws.SetPaneCWD(pane, normalizeCWD(ev.Text))
	case protocol.EventIconTitle:
		// Icon titles do not identify the session; OSC 0/2 is the title.
	default:
		// Other events do not carry session metadata.
	}
}

// sessionMeta builds one listing entry from core state. cwd is the sanitized
// display value captured from the same report; the workspace only stores a
// filesystem path when one is safe to use.
func sessionMeta(info core.SessionInfo, cwd string) protocol.SessionMeta {
	if cwd == "" {
		cwd = displayCWD(info.CWD)
	}
	sum := summary(info)
	sum.Name = displayText(sum.Name, metaNameRunes)
	return protocol.SessionMeta{
		Summary:    sum,
		ActivePane: protocol.PaneID(info.ActivePane),
		Title:      displayText(info.Title, metaTitleRunes),
		CWD:        displayText(cwd, metaCWDRunes),
	}
}

// cwdDisplay returns the display form of the active pane's last OSC 7 report.
func (s *Server) cwdDisplay(pane core.PaneID) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cwdText[pane]
}

// displayText sanitizes untrusted display text and caps it.
func displayText(s string, maxRunes int) string {
	if s == "" {
		return ""
	}
	return policy.SanitizeText(s, maxRunes)
}

// displayCWD returns a sanitized display value: a local path when the report
// names one, otherwise the original URI (metadata only).
func displayCWD(raw string) string {
	return displayText(cwd.Display(raw), metaCWDRunes)
}

// normalizeCWD turns an OSC 7 report into a filesystem path safe to use as a
// session root. Only an absolute path or a file URI for this machine is a
// path; anything else is metadata only and must not redirect a relative
// transfer or a new pane's working directory.
func normalizeCWD(raw string) string {
	return cwd.Path(raw)
}

// listSessionMeta answers LIST_SESSION_META. With a requested preview size it
// asks each active pane's worker for a sample and waits a bounded time for the
// replies; a slow or missing worker simply yields metadata without a preview.
func (c *clientConn) listSessionMeta(m *protocol.ListSessionMeta) error {
	if !c.allows(protocol.FeatureSessionMetadata) {
		return &protocol.Error{Code: protocol.CodeUnsupportedFeature, Message: "session-metadata was not negotiated"}
	}
	infos := c.s.ws.Sessions()
	metas := make([]protocol.SessionMeta, len(infos))
	type pending struct {
		index int
		ch    chan *protocol.WorkerPreview
		req   protocol.RequestID
	}
	var waits []pending
	wantPreview := m.Cols > 0 && m.Rows > 0
	for i, info := range infos {
		cwd := c.s.paneCWD(info.ActivePane)
		if cwd == "" {
			cwd = c.s.cwdDisplay(info.ActivePane)
		}
		metas[i] = sessionMeta(info, cwd)
		if !wantPreview || info.ActivePane == 0 {
			continue
		}
		ch := make(chan *protocol.WorkerPreview, 1)
		req := protocol.RequestID(c.s.nextReq.Add(1))
		c.s.mu.Lock()
		c.s.previewWait[req] = previewWait{ch: ch}
		c.s.mu.Unlock()
		err := c.s.sendWorker(info.ActivePane, &protocol.WorkerPreviewRequest{
			PaneID:    protocol.PaneID(info.ActivePane),
			RequestID: req,
			Cols:      m.Cols,
			Rows:      m.Rows,
		})
		if err != nil {
			c.s.mu.Lock()
			delete(c.s.previewWait, req)
			c.s.mu.Unlock()
			continue
		}
		waits = append(waits, pending{index: i, ch: ch, req: req})
	}
	if len(waits) > 0 {
		// Poll every waiter against one deadline. A sequential wait would let
		// the first slow worker consume the whole budget and discard replies
		// already buffered for later sessions.
		deadline := time.Now().Add(previewTimeout)
		remaining := waits
		for len(remaining) > 0 && time.Now().Before(deadline) {
			kept := remaining[:0]
			for _, w := range remaining {
				select {
				case pv := <-w.ch:
					if pv != nil {
						p := pv.Preview
						metas[w.index].Preview = &p
					}
				default:
					kept = append(kept, w)
				}
			}
			remaining = kept
			if len(remaining) > 0 {
				time.Sleep(2 * time.Millisecond)
			}
		}
		for _, w := range remaining {
			c.s.mu.Lock()
			delete(c.s.previewWait, w.req)
			c.s.mu.Unlock()
		}
	}
	list := &protocol.SessionMetaList{Sessions: metas}
	// Only peers that negotiated session-metadata v2 see the trailing core
	// generation; a v1 decoder rejects trailing bytes.
	if c.featureVersion(protocol.FeatureSessionMetadata) >= 2 {
		list.CoreGeneration = c.s.generation
	}
	return c.send(list)
}

// previewReply routes a worker's preview to the listing that asked for it.
func (s *Server) previewReply(m *protocol.WorkerPreview) {
	s.mu.Lock()
	wait, ok := s.previewWait[m.RequestID]
	delete(s.previewWait, m.RequestID)
	s.mu.Unlock()
	if !ok {
		return
	}
	select {
	case wait.ch <- m:
	default:
	}
}

// renameSession renames a session. Renaming is metadata-only and available to
// any authenticated local client: it never touches panes, PTYs or terminal
// state, so it does not take the controller slot.
func (c *clientConn) renameSession(m *protocol.RenameSession) error {
	if !c.allows(protocol.FeatureSessionMetadata) {
		return &protocol.Error{Code: protocol.CodeUnsupportedFeature, Message: "session-metadata was not negotiated"}
	}
	info, ok := c.s.ws.Session(core.SessionID(m.SessionID))
	if !ok {
		return core.ErrSessionNotFound
	}
	_, coreID, _ := c.attachment()
	if info.Controller != 0 && info.Controller != coreID {
		return notController()
	}
	name := strings.TrimSpace(policy.SanitizeText(m.Name, metaNameRunes))
	if name == "" {
		return &protocol.Error{Code: protocol.CodeBadRequest, Message: "session name is empty"}
	}
	if err := c.s.ws.SetSessionName(core.SessionID(m.SessionID), name); err != nil {
		return err
	}
	msg := &protocol.SessionRenamed{SessionID: m.SessionID, Name: name}
	c.s.broadcastAll(func(cc *clientConn) bool {
		return cc.allows(protocol.FeatureSessionMetadata)
	}, msg)
	return nil
}

// broadcastAll sends a message to every connection matched by keep.
func (s *Server) broadcastAll(keep func(*clientConn) bool, msg protocol.Message) {
	s.mu.Lock()
	conns := make([]*clientConn, 0, len(s.conns))
	for _, c := range s.conns {
		if keep(c) {
			conns = append(conns, c)
		}
	}
	s.mu.Unlock()
	for _, c := range conns {
		_ = c.send(msg)
	}
}
