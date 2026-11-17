package worker

import (
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/vt"
)

// ProtocolState converts the frame's always-current state to the wire type.
func (f *Frame) ProtocolState() protocol.PaneState {
	return protocol.PaneState{
		Cols:            uint16(f.Cols),
		Rows:            uint16(f.Rows),
		Scrollback:      uint32(f.Scrollback),
		CellPx:          protocol.CellSize{W: uint16(f.CellW), H: uint16(f.CellH)},
		Cursor:          f.Cursor,
		CursorOverrides: f.CursorOverrides,
		Modes:           f.Modes,
		Colors:          f.Colors,
		Reverse:         f.Reverse,
		Title:           f.Title,
		CWD:             f.CWD,
	}
}

// ProtocolRows converts frame rows to wire rows.
func (f *Frame) ProtocolRows() []protocol.CellRow {
	out := make([]protocol.CellRow, len(f.UpdateRows))
	for i, row := range f.UpdateRows {
		out[i] = protocol.CellRow{Index: uint16(row.Y), Wrapped: row.Wrapped, Cells: row.Cells}
	}
	return out
}

// WorkerFull converts this full frame to a WORKER_FULL message.
func (f *Frame) WorkerFull(generation uint64) *protocol.WorkerFull {
	return &protocol.WorkerFull{
		PaneID: protocol.PaneID(f.PaneID),
		Snapshot: protocol.PaneSnapshot{
			Generation:  generation,
			FirstDocRow: uint64(f.Scrollback),
			State:       f.ProtocolState(),
			Clusters:    f.Clusters,
			Links:       f.Links,
			Rows:        f.ProtocolRows(),
		},
	}
}

// WorkerDamage converts this damage frame to a WORKER_DAMAGE message.
func (f *Frame) WorkerDamage(generation uint64) *protocol.WorkerDamage {
	return &protocol.WorkerDamage{
		PaneID: protocol.PaneID(f.PaneID),
		Damage: protocol.PaneDamage{
			Generation: generation,
			State:      f.ProtocolState(),
			Clusters:   f.Clusters,
			Links:      f.Links,
			Rows:       f.ProtocolRows(),
		},
	}
}

// WorkerState converts this frame's state (no rows) to a WORKER_STATE message.
func (f *Frame) WorkerState(generation uint64) *protocol.WorkerState {
	return &protocol.WorkerState{
		PaneID:     protocol.PaneID(f.PaneID),
		Generation: generation,
		State:      f.ProtocolState(),
	}
}

// WorkerRows converts a history page to a WORKER_ROWS reply.
func (h *History) WorkerRows(paneID uint64, requestID uint64) *protocol.WorkerRows {
	rows := make([]protocol.CellRow, len(h.Rows))
	for i := range h.Rows {
		rows[i] = protocol.CellRow{Index: uint16(i), Wrapped: h.Wrapped[i], Cells: h.Rows[i]}
	}
	return &protocol.WorkerRows{
		PaneID:    protocol.PaneID(paneID),
		RequestID: protocol.RequestID(requestID),
		History: protocol.PaneHistory{
			FirstDocRow: uint64(h.First),
			Clusters:    h.Clusters,
			Links:       h.Links,
			Rows:        rows,
		},
	}
}

// ProtocolEvent maps one vt event to the presentation-neutral wire envelope.
// ok is false for event kinds whose wire payload is not implemented yet
// (inline images). Clipboard events receive requestID so a client can answer
// with POLICY_REPLY.
func ProtocolEvent(ev vt.Event, requestID protocol.RequestID) (protocol.PaneEvent, bool) {
	switch ev.Kind {
	case vt.EventTitle:
		return protocol.PaneEvent{Kind: protocol.EventTitle, Text: ev.Text}, true
	case vt.EventIconTitle:
		return protocol.PaneEvent{Kind: protocol.EventIconTitle, Text: ev.Text}, true
	case vt.EventBell:
		return protocol.PaneEvent{Kind: protocol.EventBell}, true
	case vt.EventCWD:
		return protocol.PaneEvent{Kind: protocol.EventCWD, Text: ev.Text}, true
	case vt.EventNotification:
		return protocol.PaneEvent{Kind: protocol.EventNotification, Title: ev.Title, Body: ev.Body}, true
	case vt.EventClipboard:
		return protocol.PaneEvent{
			Kind:      protocol.EventClipboard,
			RequestID: requestID,
			Selection: ev.Selection,
			Data:      ev.Data,
			Query:     ev.Query,
		}, true
	case vt.EventPrompt:
		return protocol.PaneEvent{
			Kind:       protocol.EventShellIntegration,
			PromptKind: ev.PromptKind,
			ExitCode:   int32(ev.ExitCode),
		}, true
	case vt.EventPointerShape:
		return protocol.PaneEvent{Kind: protocol.EventPointerShape, Text: ev.Text}, true
	case vt.EventFont:
		return protocol.PaneEvent{Kind: protocol.EventFont, Text: ev.Text}, true
	case vt.EventImage:
		return protocol.PaneEvent{}, false
	default:
		return protocol.PaneEvent{}, false
	}
}
