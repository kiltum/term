package server

import (
	"sort"
	"strings"

	"github.com/kiltum/term/internal/core"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/vt"
)

// program-status aggregate handling for OSC 7501. The core caches the records
// workers report so unattached sessions can be listed; it never parses
// terminal output.

// applyProgramRecords replaces one pane's cached record set and notifies
// feature clients with one full-state message. Core-assigned Seq lets a client
// discard a stale replay that raced a newer live update.
func (s *Server) applyProgramRecords(pane core.PaneID, records []protocol.ProgramStatus) {
	if len(records) > protocol.MaxProgramRecords {
		records = records[:protocol.MaxProgramRecords]
	}
	s.mu.Lock()
	s.programSeq[pane]++
	seq := s.programSeq[pane]
	if len(records) == 0 {
		delete(s.program, pane)
	} else {
		set := make(map[string]protocol.ProgramStatus, len(records))
		for _, rec := range records {
			set[rec.ID] = rec
		}
		s.program[pane] = set
	}
	s.mu.Unlock()
	s.broadcastProgramState(pane, seq, records)
}

// broadcastProgramState sends one PANE_PROGRAM to feature clients.
func (s *Server) broadcastProgramState(pane core.PaneID, seq uint64, records []protocol.ProgramStatus) {
	info, ok := s.ws.Pane(pane)
	if !ok {
		return
	}
	msg := &protocol.PaneProgram{
		PaneID:  protocol.PaneID(pane),
		Seq:     seq,
		Records: records,
	}
	s.broadcastToSessionFeature(protocol.SessionID(info.SessionID), protocol.FeatureProgramStatus, msg)
}

// broadcastToSessionFeature sends to session clients that advertised feature.
// Transfer-only clients receive no pane data stream.
func (s *Server) broadcastToSessionFeature(sid protocol.SessionID, feature string, msg protocol.Message) {
	s.mu.Lock()
	conns := make([]*clientConn, 0, len(s.conns))
	for _, c := range s.conns {
		if c.sessionID() == sid {
			conns = append(conns, c)
		}
	}
	s.mu.Unlock()
	for _, c := range conns {
		if c.allows(feature) && !transferOnly(c) {
			_ = c.send(msg)
		}
	}
}

func transferOnly(c *clientConn) bool {
	_, _, mode := c.attachment()
	return mode == protocol.AttachTransfer
}

// listSessionProgram answers LIST_SESSION_PROGRAM with one aggregate per
// session. Records are collected from every pane of the session.
func (c *clientConn) listSessionProgram() error {
	if !c.allows(protocol.FeatureProgramStatus) {
		return &protocol.Error{Code: protocol.CodeUnsupportedFeature, Message: "program-status was not negotiated"}
	}
	infos := c.s.ws.Sessions()
	out := make([]protocol.SessionProgram, 0, len(infos))
	for _, info := range infos {
		out = append(out, c.s.sessionProgramAggregate(info))
	}
	return c.send(&protocol.SessionProgramList{Sessions: out})
}

// sessionProgramAggregate combines every pane record in a session. The most
// urgent state wins: blocked > error > working > done > idle.
func (s *Server) sessionProgramAggregate(info core.SessionInfo) protocol.SessionProgram {
	agg := protocol.SessionProgram{SessionID: protocol.SessionID(info.ID)}
	s.mu.Lock()
	defer s.mu.Unlock()
	var best *protocol.ProgramStatus
	bestRank := 0
	var bestPane core.PaneID
	for _, tab := range info.Tabs {
		for _, pane := range tab.Root.Panes() {
			for _, rec := range s.program[pane] {
				switch rec.State {
				case vt.ProgramStateUnknown:
					continue
				case vt.ProgramIdle:
					agg.Idle++
				case vt.ProgramWorking:
					agg.Working++
				case vt.ProgramDone:
					agg.Done++
				case vt.ProgramBlocked:
					agg.Blocked++
				case vt.ProgramError:
					agg.Error++
				}
				rank := programRank(rec.State)
				if rank > bestRank || (rank == bestRank && best != nil &&
					(rec.ID < best.ID || (rec.ID == best.ID && pane < bestPane))) {
					copied := rec
					best = &copied
					bestRank = rank
					bestPane = pane
				}
			}
		}
	}
	if best == nil {
		return agg
	}
	agg.HasState = true
	agg.State = best.State
	agg.Kind = best.Kind
	agg.App = displayText(s.inheritedProgramApp(bestPane, best.ID), protocol.MaxProgramAppLen)
	agg.Title = displayText(best.Title, metaTitleRunes)
	agg.Msg = displayText(best.Msg, protocol.MaxProgramMsgLen)
	return agg
}

// programRank orders states by how much attention they deserve.
func programRank(state vt.ProgramState) int {
	switch state {
	case vt.ProgramStateUnknown:
		return 0
	case vt.ProgramBlocked:
		return 5
	case vt.ProgramError:
		return 4
	case vt.ProgramWorking:
		return 3
	case vt.ProgramDone:
		return 2
	case vt.ProgramIdle:
		return 1
	default:
		return 0
	}
}

// inheritedProgramApp resolves app inheritance within one pane's records.
func (s *Server) inheritedProgramApp(pane core.PaneID, id string) string {
	records := s.program[pane]
	for {
		if rec, ok := records[id]; ok && rec.App != "" {
			return rec.App
		}
		slash := strings.LastIndexByte(id, '/')
		if slash < 0 {
			if id == "" {
				return ""
			}
			id = ""
			continue
		}
		id = id[:slash]
	}
}

// sendProgramSnapshot replays the cached records to a newly attached client.
// Full pane snapshots do not carry OSC 7501 records (the baseline state layout
// is frozen), so the core replays what it has after ATTACHED.
func (c *clientConn) sendProgramSnapshot(sid protocol.SessionID) {
	if !c.allows(protocol.FeatureProgramStatus) {
		return
	}
	info, ok := c.s.ws.Session(core.SessionID(sid))
	if !ok {
		return
	}
	for _, tab := range info.Tabs {
		for _, pane := range tab.Root.Panes() {
			c.s.mu.Lock()
			seq := c.s.programSeq[pane]
			records := make([]protocol.ProgramStatus, 0, len(c.s.program[pane]))
			for _, rec := range c.s.program[pane] {
				records = append(records, rec)
			}
			c.s.mu.Unlock()
			if len(records) == 0 && seq == 0 {
				// A new connection starts with an empty program map, but a
				// reconnecting client may still hold records that were cleared.
				continue
			}
			sort.Slice(records, func(i, j int) bool { return records[i].ID < records[j].ID })
			if err := c.send(&protocol.PaneProgram{
				PaneID: protocol.PaneID(pane), Seq: seq, Records: records,
			}); err != nil {
				return
			}
		}
	}
}
