package server

import (
	"github.com/kiltum/term/internal/core"
	"github.com/kiltum/term/internal/protocol"
)

// Shared-session geometry. A PTY has one grid, but several interactive clients
// may be attached with different window sizes. Each client records the grid it
// wants per pane; the core applies the smallest requested grid (tmux behavior)
// so a small window cannot be clipped. Cell pixel size is a hint and comes from
// the client that most recently resized.

func (c *clientConn) setRequestedSize(pid protocol.PaneID, grid protocol.GridSize) {
	c.sizeMu.Lock()
	if c.sizes == nil {
		c.sizes = make(map[protocol.PaneID]protocol.GridSize)
	}
	c.sizes[pid] = grid
	c.sizeMu.Unlock()
}

func (c *clientConn) requestedSize(pid protocol.PaneID) (protocol.GridSize, bool) {
	c.sizeMu.Lock()
	defer c.sizeMu.Unlock()
	g, ok := c.sizes[pid]
	return g, ok
}

// takeRequestedSizes returns and clears this client's requests, for a detach
// that must recompute the session grid without it.
func (c *clientConn) takeRequestedSizes() map[protocol.PaneID]protocol.GridSize {
	c.sizeMu.Lock()
	defer c.sizeMu.Unlock()
	sizes := c.sizes
	c.sizes = nil
	return sizes
}

// minRequestedSize returns the smallest grid any resize-capable client attached
// to sid asked for pid.
func (s *Server) minRequestedSize(sid protocol.SessionID, pid protocol.PaneID) (protocol.GridSize, bool) {
	s.mu.Lock()
	conns := make([]*clientConn, 0, len(s.conns))
	for _, c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.Unlock()

	var best protocol.GridSize
	found := false
	for _, other := range conns {
		osid, coreID, mode := other.attachment()
		if osid != sid || coreID == 0 || !mode.Resize() {
			continue
		}
		g, ok := other.requestedSize(pid)
		if !ok {
			continue
		}
		if !found {
			best = g
			found = true
			continue
		}
		best.Cols = min(best.Cols, g.Cols)
		best.Rows = min(best.Rows, g.Rows)
	}
	return best, found
}

// resizeAfterDetach recomputes the panes a departing client had sized. It is
// called after the client's attachment is cleared, so only remaining clients
// count. With no resize client left the session keeps its last grid.
func (s *Server) resizeAfterDetach(sid protocol.SessionID, sizes map[protocol.PaneID]protocol.GridSize) {
	for pid := range sizes {
		grid, ok := s.minRequestedSize(sid, pid)
		if !ok {
			continue
		}
		_ = s.sendWorker(core.PaneID(pid), &protocol.WorkerResize{
			PaneID: pid,
			Cols:   grid.Cols,
			Rows:   grid.Rows,
		})
	}
}
