package protocol

import "fmt"

// ListSessions requests the session summaries. It carries no fields.
type ListSessions struct{}

// Type implements [Message].
func (*ListSessions) Type() MessageType { return TypeListSessions }

// Encode implements [Message].
func (*ListSessions) Encode() ([]byte, error) { return nil, nil }

// DecodeListSessions decodes an empty LIST_SESSIONS payload.
func DecodeListSessions(payload []byte) (*ListSessions, error) {
	if err := newDecBuf(payload).finish(); err != nil {
		return nil, err
	}
	return &ListSessions{}, nil
}

// CreateSession asks the core to start a session with one pane.
type CreateSession struct {
	// Name is the display name.
	Name string
	// Grid is the initial grid in cells.
	Grid GridSize
	// CellPx is the initial cell size in device pixels.
	CellPx CellSize
}

// Type implements [Message].
func (*CreateSession) Type() MessageType { return TypeCreateSession }

// Encode implements [Message].
func (m *CreateSession) Encode() ([]byte, error) {
	enc := &encBuf{}
	if err := enc.name(m.Name); err != nil {
		return nil, err
	}
	enc.grid(m.Grid)
	enc.cell(m.CellPx)
	return enc.b, nil
}

// DecodeCreateSession decodes a CREATE_SESSION payload.
func DecodeCreateSession(payload []byte) (*CreateSession, error) {
	dec := newDecBuf(payload)
	m := &CreateSession{
		Name:   dec.name(),
		Grid:   dec.grid(),
		CellPx: dec.cell(),
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// CreateSessionEx creates a session with one pane and an explicit worker
// configuration. It is the feature-gated form of CreateSession: the core
// advertises "session-config" before a client sends it.
type CreateSessionEx struct {
	// Name is the session display name.
	Name string
	// Grid is the initial grid in cells.
	Grid GridSize
	// CellPx is the initial cell size in device pixels.
	CellPx CellSize
	// Config overrides the core's session config. Empty fields inherit the
	// core's configured shell, environment, directory and scrollback.
	Config WorkerSessionConfig
}

// Type implements [Message].
func (*CreateSessionEx) Type() MessageType { return TypeCreateSessionEx }

// Encode implements [Message].
func (m *CreateSessionEx) Encode() ([]byte, error) {
	enc := &encBuf{}
	if err := enc.name(m.Name); err != nil {
		return nil, err
	}
	enc.grid(m.Grid)
	enc.cell(m.CellPx)
	if err := enc.workerSessionConfig(&m.Config); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodeCreateSessionEx decodes a CREATE_SESSION_EX payload.
func DecodeCreateSessionEx(payload []byte) (*CreateSessionEx, error) {
	dec := newDecBuf(payload)
	m := &CreateSessionEx{
		Name:   dec.name(),
		Grid:   dec.grid(),
		CellPx: dec.cell(),
		Config: dec.workerSessionConfig(),
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// Attach attaches the client to a session.
type Attach struct {
	// SessionID is the session to attach to.
	SessionID SessionID
	// Mode is the requested controller or observer role.
	Mode AttachMode
	// Grid is the client's grid in cells.
	Grid GridSize
	// CellPx is the client's cell size in device pixels.
	CellPx CellSize
	// QueryBaseline is optional for an observer and expected from a
	// controller.
	QueryBaseline *QueryBaseline
}

// Type implements [Message].
func (*Attach) Type() MessageType { return TypeAttach }

// Encode implements [Message].
func (m *Attach) Encode() ([]byte, error) {
	if !m.Mode.Valid() {
		return nil, fmt.Errorf("%w: attach mode %d", ErrInvalidPayload, m.Mode)
	}
	enc := &encBuf{}
	enc.u64(uint64(m.SessionID))
	enc.u8(uint8(m.Mode))
	enc.grid(m.Grid)
	enc.cell(m.CellPx)
	enc.optionalBaseline(m.QueryBaseline)
	return enc.b, nil
}

// DecodeAttach decodes an ATTACH payload.
func DecodeAttach(payload []byte) (*Attach, error) {
	dec := newDecBuf(payload)
	m := &Attach{
		SessionID: SessionID(dec.u64()),
		Mode:      AttachMode(dec.u8()),
		Grid:      dec.grid(),
		CellPx:    dec.cell(),
	}
	if dec.err == nil && !m.Mode.Valid() {
		dec.fail(fmt.Errorf("%w: attach mode %d", ErrInvalidPayload, m.Mode))
	}
	m.QueryBaseline = dec.optionalBaseline()
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// Detach closes this client's attachment without touching the PTY. It carries
// no fields.
type Detach struct{}

// Type implements [Message].
func (*Detach) Type() MessageType { return TypeDetach }

// Encode implements [Message].
func (*Detach) Encode() ([]byte, error) { return nil, nil }

// DecodeDetach decodes an empty DETACH payload.
func DecodeDetach(payload []byte) (*Detach, error) {
	if err := newDecBuf(payload).finish(); err != nil {
		return nil, err
	}
	return &Detach{}, nil
}

// CreateTab asks the core to create a tab with one pane.
type CreateTab struct {
	// SessionID is the session that owns the new tab.
	SessionID SessionID
}

// Type implements [Message].
func (*CreateTab) Type() MessageType { return TypeCreateTab }

// Encode implements [Message].
func (m *CreateTab) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.SessionID))
	return enc.b, nil
}

// DecodeCreateTab decodes a CREATE_TAB payload.
func DecodeCreateTab(payload []byte) (*CreateTab, error) {
	dec := newDecBuf(payload)
	m := &CreateTab{SessionID: SessionID(dec.u64())}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// SplitPane asks the core to split a pane and start a new one.
type SplitPane struct {
	// PaneID is the pane to split.
	PaneID PaneID
	// Direction is where the new pane is placed.
	Direction SplitDirection
}

// Type implements [Message].
func (*SplitPane) Type() MessageType { return TypeSplitPane }

// Encode implements [Message].
func (m *SplitPane) Encode() ([]byte, error) {
	if m.Direction > SplitDown {
		return nil, fmt.Errorf("%w: split direction %d", ErrInvalidPayload, m.Direction)
	}
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	enc.u8(uint8(m.Direction))
	return enc.b, nil
}

// DecodeSplitPane decodes a SPLIT_PANE payload.
func DecodeSplitPane(payload []byte) (*SplitPane, error) {
	dec := newDecBuf(payload)
	m := &SplitPane{
		PaneID:    PaneID(dec.u64()),
		Direction: SplitDirection(dec.u8()),
	}
	if dec.err == nil && m.Direction > SplitDown {
		dec.fail(fmt.Errorf("%w: split direction %d", ErrInvalidPayload, m.Direction))
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// ClosePane asks the core to close a pane and its PTY.
type ClosePane struct {
	// PaneID is the pane to close.
	PaneID PaneID
}

// Type implements [Message].
func (*ClosePane) Type() MessageType { return TypeClosePane }

// Encode implements [Message].
func (m *ClosePane) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	return enc.b, nil
}

// DecodeClosePane decodes a CLOSE_PANE payload.
func DecodeClosePane(payload []byte) (*ClosePane, error) {
	dec := newDecBuf(payload)
	m := &ClosePane{PaneID: PaneID(dec.u64())}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// CloseTab asks the core to close a tab and its panes.
type CloseTab struct {
	// TabID is the tab to close.
	TabID TabID
}

// Type implements [Message].
func (*CloseTab) Type() MessageType { return TypeCloseTab }

// Encode implements [Message].
func (m *CloseTab) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.TabID))
	return enc.b, nil
}

// DecodeCloseTab decodes a CLOSE_TAB payload.
func DecodeCloseTab(payload []byte) (*CloseTab, error) {
	dec := newDecBuf(payload)
	m := &CloseTab{TabID: TabID(dec.u64())}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// SetRatio updates a split node's ratio. The core validates and clamps it.
type SetRatio struct {
	// NodeID is the split node to update.
	NodeID NodeID
	// Ratio is the split ratio in basis points (0..10000).
	Ratio uint16
}

// Type implements [Message].
func (*SetRatio) Type() MessageType { return TypeSetRatio }

// Encode implements [Message].
func (m *SetRatio) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.NodeID))
	enc.u16(m.Ratio)
	return enc.b, nil
}

// DecodeSetRatio decodes a SET_RATIO payload.
func DecodeSetRatio(payload []byte) (*SetRatio, error) {
	dec := newDecBuf(payload)
	m := &SetRatio{NodeID: NodeID(dec.u64()), Ratio: dec.u16()}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// SetActivePane selects a session's active pane.
type SetActivePane struct {
	// PaneID is the pane to make active.
	PaneID PaneID
}

// Type implements [Message].
func (*SetActivePane) Type() MessageType { return TypeSetActivePane }

// Encode implements [Message].
func (m *SetActivePane) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	return enc.b, nil
}

// DecodeSetActivePane decodes a SET_ACTIVE_PANE payload.
func DecodeSetActivePane(payload []byte) (*SetActivePane, error) {
	dec := newDecBuf(payload)
	m := &SetActivePane{PaneID: PaneID(dec.u64())}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// SetActiveTab selects a session's visible tab.
type SetActiveTab struct {
	// TabID is the tab to make active.
	TabID TabID
}

// Type implements [Message].
func (*SetActiveTab) Type() MessageType { return TypeSetActiveTab }

// Encode implements [Message].
func (m *SetActiveTab) Encode() ([]byte, error) {
	if m.TabID == 0 {
		return nil, fmt.Errorf("%w: active tab id is zero", ErrInvalidPayload)
	}
	enc := &encBuf{}
	enc.u64(uint64(m.TabID))
	return enc.b, nil
}

// DecodeSetActiveTab decodes a SET_ACTIVE_TAB payload.
func DecodeSetActiveTab(payload []byte) (*SetActiveTab, error) {
	dec := newDecBuf(payload)
	m := &SetActiveTab{TabID: TabID(dec.u64())}
	if dec.err == nil && m.TabID == 0 {
		dec.fail(fmt.Errorf("%w: active tab id is zero", ErrInvalidPayload))
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// SetController asks the core to promote a client to controller.
type SetController struct {
	// ClientID is the client to promote.
	ClientID ClientID
}

// Type implements [Message].
func (*SetController) Type() MessageType { return TypeSetController }

// Encode implements [Message].
func (m *SetController) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.ClientID))
	return enc.b, nil
}

// DecodeSetController decodes a SET_CONTROLLER payload.
func DecodeSetController(payload []byte) (*SetController, error) {
	dec := newDecBuf(payload)
	m := &SetController{ClientID: ClientID(dec.u64())}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// SetPaneSize resizes a pane. Only the controller may send it.
type SetPaneSize struct {
	// PaneID is the pane to resize.
	PaneID PaneID
	// Cols is the new column count.
	Cols uint16
	// Rows is the new row count.
	Rows uint16
	// CellPx is the current cell size in device pixels.
	CellPx CellSize
}

// Type implements [Message].
func (*SetPaneSize) Type() MessageType { return TypeSetPaneSize }

// Encode implements [Message].
func (m *SetPaneSize) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	enc.u16(m.Cols)
	enc.u16(m.Rows)
	enc.cell(m.CellPx)
	return enc.b, nil
}

// DecodeSetPaneSize decodes a SET_PANE_SIZE payload.
func DecodeSetPaneSize(payload []byte) (*SetPaneSize, error) {
	dec := newDecBuf(payload)
	m := &SetPaneSize{
		PaneID: PaneID(dec.u64()),
		Cols:   dec.u16(),
		Rows:   dec.u16(),
		CellPx: dec.cell(),
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	// A zero or oversized grid must not reach setRequestedSize: the core takes
	// the smallest request across clients, so one bad value would poison the
	// shared geometry until that client detaches.
	if m.Cols < 1 || m.Cols > MaxGridCols {
		return nil, fmt.Errorf("%w: grid cols %d exceeds 1..%d", ErrInvalidPayload, m.Cols, MaxGridCols)
	}
	if m.Rows < 1 || m.Rows > MaxGridRows {
		return nil, fmt.Errorf("%w: grid rows %d exceeds 1..%d", ErrInvalidPayload, m.Rows, MaxGridRows)
	}
	return m, nil
}

// PaneInput writes already-encoded input bytes to a pane.
type PaneInput struct {
	// PaneID is the target pane.
	PaneID PaneID
	// Data is the encoded key, mouse or paste bytes.
	Data []byte
}

// Type implements [Message].
func (*PaneInput) Type() MessageType { return TypePaneInput }

// Encode implements [Message].
func (m *PaneInput) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	if err := enc.bytes(m.Data); err != nil {
		return nil, err
	}
	return enc.b, nil
}

// DecodePaneInput decodes a PANE_INPUT payload.
func DecodePaneInput(payload []byte) (*PaneInput, error) {
	dec := newDecBuf(payload)
	m := &PaneInput{
		PaneID: PaneID(dec.u64()),
		Data:   dec.bytes(),
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// PaneFocus reports whether a pane has keyboard focus.
type PaneFocus struct {
	// PaneID is the pane.
	PaneID PaneID
	// Focused is true when the pane gained focus.
	Focused bool
}

// Type implements [Message].
func (*PaneFocus) Type() MessageType { return TypePaneFocus }

// Encode implements [Message].
func (m *PaneFocus) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	enc.boolean(m.Focused)
	return enc.b, nil
}

// DecodePaneFocus decodes a PANE_FOCUS payload.
func DecodePaneFocus(payload []byte) (*PaneFocus, error) {
	dec := newDecBuf(payload)
	m := &PaneFocus{
		PaneID:  PaneID(dec.u64()),
		Focused: dec.boolean(),
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// SetQueryBaseline replaces the controller's query baseline.
type SetQueryBaseline struct {
	// Baseline is the new baseline.
	Baseline QueryBaseline
}

// Type implements [Message].
func (*SetQueryBaseline) Type() MessageType { return TypeSetQueryBaseline }

// Encode implements [Message].
func (m *SetQueryBaseline) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.queryBaseline(&m.Baseline)
	return enc.b, nil
}

// DecodeSetQueryBaseline decodes a SET_QUERY_BASELINE payload.
func DecodeSetQueryBaseline(payload []byte) (*SetQueryBaseline, error) {
	dec := newDecBuf(payload)
	baseline := dec.queryBaseline()
	if dec.err != nil {
		return nil, dec.err
	}
	m := &SetQueryBaseline{Baseline: *baseline}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// PaneScrollRequest asks for scrollback rows, for search or clipboard history.
type PaneScrollRequest struct {
	// PaneID is the pane to read.
	PaneID PaneID
	// FirstDocRow is the first absolute document row.
	FirstDocRow uint64
	// MaxRows is the maximum number of rows to return.
	MaxRows uint32
}

// Type implements [Message].
func (*PaneScrollRequest) Type() MessageType { return TypePaneScrollRequest }

// Encode implements [Message].
func (m *PaneScrollRequest) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	enc.u64(m.FirstDocRow)
	enc.u32(m.MaxRows)
	return enc.b, nil
}

// DecodePaneScrollRequest decodes a PANE_SCROLL_REQUEST payload.
func DecodePaneScrollRequest(payload []byte) (*PaneScrollRequest, error) {
	dec := newDecBuf(payload)
	m := &PaneScrollRequest{
		PaneID:      PaneID(dec.u64()),
		FirstDocRow: dec.u64(),
		MaxRows:     dec.u32(),
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// PolicyReply answers a POLICY_REQUEST from the core.
type PolicyReply struct {
	// RequestID matches the policy request.
	RequestID RequestID
	// Allowed is the decision.
	Allowed bool
	// Data is optional decision-specific data, such as text to use.
	Data []byte
}

// Type implements [Message].
func (*PolicyReply) Type() MessageType { return TypePolicyReply }

// Encode implements [Message].
func (m *PolicyReply) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.RequestID))
	enc.boolean(m.Allowed)
	if err := enc.bytes(m.Data); err != nil {
		return nil, err
	}
	return enc.b, nil
}

// DecodePolicyReply decodes a POLICY_REPLY payload.
func DecodePolicyReply(payload []byte) (*PolicyReply, error) {
	dec := newDecBuf(payload)
	m := &PolicyReply{
		RequestID: RequestID(dec.u64()),
		Allowed:   dec.boolean(),
		Data:      dec.bytes(),
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// DeleteSession force-removes a session and kills all its pane processes,
// regardless of which client controls it. It is gated by the "session-delete"
// feature and is meant for the session picker's destructive escape hatch.
type DeleteSession struct {
	// SessionID is the session to remove.
	SessionID SessionID
}

// Type implements [Message].
func (*DeleteSession) Type() MessageType { return TypeDeleteSession }

// Encode implements [Message].
func (m *DeleteSession) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.SessionID))
	return enc.b, nil
}

// DecodeDeleteSession decodes a DELETE_SESSION payload.
func DecodeDeleteSession(payload []byte) (*DeleteSession, error) {
	dec := newDecBuf(payload)
	m := &DeleteSession{SessionID: SessionID(dec.u64())}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// Shutdown asks the core to end sessions deliberately.
type Shutdown struct {
	// Mode selects what to end.
	Mode ShutdownMode
}

// Type implements [Message].
func (*Shutdown) Type() MessageType { return TypeShutdown }

// Encode implements [Message].
func (m *Shutdown) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u8(uint8(m.Mode))
	return enc.b, nil
}

// DecodeShutdown decodes a SHUTDOWN payload.
func DecodeShutdown(payload []byte) (*Shutdown, error) {
	dec := newDecBuf(payload)
	m := &Shutdown{Mode: ShutdownMode(dec.u8())}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// SessionList is the core's reply to LIST_SESSIONS.
type SessionList struct {
	// Sessions holds the session summaries.
	Sessions []SessionSummary
}

// Type implements [Message].
func (*SessionList) Type() MessageType { return TypeSessionList }

// Encode implements [Message].
func (m *SessionList) Encode() ([]byte, error) {
	enc := &encBuf{}
	if err := enc.sessions(m.Sessions); err != nil {
		return nil, err
	}
	return enc.b, nil
}

// DecodeSessionList decodes a SESSION_LIST payload.
func DecodeSessionList(payload []byte) (*SessionList, error) {
	dec := newDecBuf(payload)
	m := &SessionList{Sessions: dec.sessions()}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// Attached is the core's reply to ATTACH. Full pane snapshots follow it.
type Attached struct {
	// SessionID is the attached session.
	SessionID SessionID
	// Tabs is every tab in the session, in display order.
	Tabs []TabTopology
	// ActiveTab is the visible tab, or zero when no tab is active.
	ActiveTab TabID
	// PaneIDs lists every pane in the session.
	PaneIDs []PaneID
}

// Type implements [Message].
func (*Attached) Type() MessageType { return TypeAttached }

// Encode implements [Message].
func (m *Attached) Encode() ([]byte, error) {
	if len(m.PaneIDs) > MaxPaneIDs {
		return nil, fmt.Errorf("%w: pane id count %d exceeds %d", ErrInvalidPayload, len(m.PaneIDs), MaxPaneIDs)
	}
	enc := &encBuf{}
	enc.u64(uint64(m.SessionID))
	if err := enc.appendTabs(m.Tabs, m.ActiveTab); err != nil {
		return nil, err
	}
	enc.u16(uint16(len(m.PaneIDs)))
	for _, paneID := range m.PaneIDs {
		enc.u64(uint64(paneID))
	}
	return enc.bounded()
}

// DecodeAttached decodes an ATTACHED payload.
func DecodeAttached(payload []byte) (*Attached, error) {
	dec := newDecBuf(payload)
	m := &Attached{SessionID: SessionID(dec.u64())}
	m.Tabs, m.ActiveTab = dec.readTabs()
	count := int(dec.u16())
	if dec.err != nil {
		return nil, dec.err
	}
	if count > MaxPaneIDs {
		dec.fail(fmt.Errorf("%w: pane id count %d exceeds %d", ErrInvalidPayload, count, MaxPaneIDs))
		return nil, dec.err
	}
	if count > (len(dec.b)-dec.off)/8 {
		dec.fail(fmt.Errorf("%w: pane id count %d exceeds remaining bytes", ErrInvalidPayload, count))
		return nil, dec.err
	}
	if count > 0 {
		m.PaneIDs = make([]PaneID, 0, count)
		for i := 0; i < count; i++ {
			m.PaneIDs = append(m.PaneIDs, PaneID(dec.u64()))
		}
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// Topology is a full tab/pane tree update for a session.
type Topology struct {
	// SessionID is the session whose topology changed.
	SessionID SessionID
	// Tabs is every tab in the session, in display order.
	Tabs []TabTopology
	// ActiveTab is the visible tab, or zero when no tab is active.
	ActiveTab TabID
}

// Type implements [Message].
func (*Topology) Type() MessageType { return TypeTopology }

// Encode implements [Message].
func (m *Topology) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.SessionID))
	if err := enc.appendTabs(m.Tabs, m.ActiveTab); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodeTopology decodes a TOPOLOGY payload.
func DecodeTopology(payload []byte) (*Topology, error) {
	dec := newDecBuf(payload)
	m := &Topology{SessionID: SessionID(dec.u64())}
	m.Tabs, m.ActiveTab = dec.readTabs()
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// PaneChanged reports a pane's liveness.
type PaneChanged struct {
	// PaneID is the pane whose state changed.
	PaneID PaneID
	// State is the new liveness state.
	State PaneLiveness
	// ExitCode is the child exit status when known.
	ExitCode int32
}

// Type implements [Message].
func (*PaneChanged) Type() MessageType { return TypePaneChanged }

// Encode implements [Message].
func (m *PaneChanged) Encode() ([]byte, error) {
	if m.State > PaneCrashed {
		return nil, fmt.Errorf("%w: pane state %d", ErrInvalidPayload, m.State)
	}
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	enc.u8(uint8(m.State))
	enc.i32(m.ExitCode)
	return enc.b, nil
}

// DecodePaneChanged decodes a PANE_CHANGED payload.
func DecodePaneChanged(payload []byte) (*PaneChanged, error) {
	dec := newDecBuf(payload)
	m := &PaneChanged{
		PaneID:   PaneID(dec.u64()),
		State:    PaneLiveness(dec.u8()),
		ExitCode: dec.i32(),
	}
	if dec.err == nil && m.State > PaneCrashed {
		dec.fail(fmt.Errorf("%w: pane state %d", ErrInvalidPayload, m.State))
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// SessionClosed reports that a session ended.
type SessionClosed struct {
	// SessionID is the ended session.
	SessionID SessionID
	// Reason is a human-readable reason.
	Reason string
}

// Type implements [Message].
func (*SessionClosed) Type() MessageType { return TypeSessionClosed }

// Encode implements [Message].
func (m *SessionClosed) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.SessionID))
	if err := enc.name(m.Reason); err != nil {
		return nil, err
	}
	return enc.b, nil
}

// DecodeSessionClosed decodes a SESSION_CLOSED payload.
func DecodeSessionClosed(payload []byte) (*SessionClosed, error) {
	dec := newDecBuf(payload)
	m := &SessionClosed{
		SessionID: SessionID(dec.u64()),
		Reason:    dec.name(),
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// PaneFull is a complete pane snapshot sent on attach or resync.
type PaneFull struct {
	// PaneID is the pane the snapshot describes.
	PaneID PaneID
	// Snapshot is the full state, tables and every visible row.
	Snapshot PaneSnapshot
}

// Type implements [Message].
func (*PaneFull) Type() MessageType { return TypePaneFull }

// Encode implements [Message].
func (m *PaneFull) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	if err := enc.paneSnapshot(&m.Snapshot); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodePaneFull decodes a PANE_FULL payload.
func DecodePaneFull(payload []byte) (*PaneFull, error) {
	dec := newDecBuf(payload)
	m := &PaneFull{PaneID: PaneID(dec.u64())}
	m.Snapshot = dec.paneSnapshot()
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// PaneDamageUpdate is a client-facing damaged-row frame. It is named
// PaneDamageUpdate because PaneDamage is the shared wire payload type carried
// in its Damage field; the message type is still PANE_DAMAGE.
type PaneDamageUpdate struct {
	// PaneID is the pane the damage describes.
	PaneID PaneID
	// Damage is the state and changed rows.
	Damage PaneDamage
}

// Type implements [Message].
func (*PaneDamageUpdate) Type() MessageType { return TypePaneDamage }

// Encode implements [Message].
func (m *PaneDamageUpdate) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	if err := enc.paneDamage(&m.Damage); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodePaneDamageUpdate decodes a PANE_DAMAGE payload.
func DecodePaneDamageUpdate(payload []byte) (*PaneDamageUpdate, error) {
	dec := newDecBuf(payload)
	m := &PaneDamageUpdate{PaneID: PaneID(dec.u64())}
	m.Damage = dec.paneDamage()
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// PaneRows carries a bounded block of pane rows. The core uses it for the
// panes rows that follow damage and for scrollback pages requested by
// PANE_SCROLL_REQUEST; PANE_HISTORY carries the same payload shape when a
// sender wants to label a page explicitly.
type PaneRows struct {
	// PaneID is the pane the rows belong to.
	PaneID PaneID
	// RequestID matches the PANE_SCROLL_REQUEST, or is zero for unsolicited
	// rows.
	RequestID RequestID
	// History is the row block.
	History PaneHistory
}

// Type implements [Message].
func (*PaneRows) Type() MessageType { return TypePaneRows }

// Encode implements [Message].
func (m *PaneRows) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	enc.u64(uint64(m.RequestID))
	if err := enc.paneHistory(&m.History); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodePaneRows decodes a PANE_ROWS payload.
func DecodePaneRows(payload []byte) (*PaneRows, error) {
	dec := newDecBuf(payload)
	m := &PaneRows{
		PaneID:    PaneID(dec.u64()),
		RequestID: RequestID(dec.u64()),
	}
	m.History = dec.paneHistory()
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// PaneStateUpdate carries pane state with no row data. It is named
// PaneStateUpdate because PaneState is the shared payload type carried in its
// State field; the message type is still PANE_STATE.
type PaneStateUpdate struct {
	// PaneID is the pane the state describes.
	PaneID PaneID
	// Generation is the snapshot generation the state applies to.
	Generation uint64
	// State is the current pane state.
	State PaneState
}

// Type implements [Message].
func (*PaneStateUpdate) Type() MessageType { return TypePaneState }

// Encode implements [Message].
func (m *PaneStateUpdate) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	enc.u64(m.Generation)
	if err := enc.paneState(&m.State); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodePaneStateUpdate decodes a PANE_STATE payload.
func DecodePaneStateUpdate(payload []byte) (*PaneStateUpdate, error) {
	dec := newDecBuf(payload)
	m := &PaneStateUpdate{
		PaneID:     PaneID(dec.u64()),
		Generation: dec.u64(),
	}
	m.State = dec.paneState()
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// PaneHistoryReply is the reply to PANE_SCROLL_REQUEST. It is named
// PaneHistoryReply because PaneHistory is the shared payload type carried in
// its History field; the message type is still PANE_HISTORY. Its layout matches
// PANE_ROWS; the two names let a sender distinguish a scroll request response
// from an unsolicited row block.
type PaneHistoryReply struct {
	// PaneID is the pane the page belongs to.
	PaneID PaneID
	// RequestID matches the PANE_SCROLL_REQUEST.
	RequestID RequestID
	// History is the scrollback page.
	History PaneHistory
}

// Type implements [Message].
func (*PaneHistoryReply) Type() MessageType { return TypePaneHistory }

// Encode implements [Message].
func (m *PaneHistoryReply) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	enc.u64(uint64(m.RequestID))
	if err := enc.paneHistory(&m.History); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodePaneHistoryReply decodes a PANE_HISTORY payload.
func DecodePaneHistoryReply(payload []byte) (*PaneHistoryReply, error) {
	dec := newDecBuf(payload)
	m := &PaneHistoryReply{
		PaneID:    PaneID(dec.u64()),
		RequestID: RequestID(dec.u64()),
	}
	m.History = dec.paneHistory()
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// Event carries one terminal side effect to a client, such as a title, bell,
// notification, clipboard request, cwd or shell-integration mark.
type Event struct {
	// PaneID is the pane that produced the event.
	PaneID PaneID
	// Event is the presentation-neutral event envelope.
	Event PaneEvent
}

// Type implements [Message].
func (*Event) Type() MessageType { return TypeEvent }

// Encode implements [Message].
func (m *Event) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	if err := enc.paneEvent(&m.Event); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodeEvent decodes an EVENT payload.
func DecodeEvent(payload []byte) (*Event, error) {
	dec := newDecBuf(payload)
	m := &Event{PaneID: PaneID(dec.u64())}
	m.Event = dec.paneEvent()
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// PolicyRequest asks the controller for a policy decision. The reply is a
// POLICY_REPLY with the same request id. Only clipboard writes and desktop
// notifications can request a decision; every other event kind is one-way.
type PolicyRequest struct {
	// RequestID correlates the request with its POLICY_REPLY.
	RequestID RequestID
	// Event is the policy payload. Kind must be EventClipboard or
	// EventNotification. For a clipboard request the embedded event request id
	// is set from RequestID, so the two never disagree on the wire.
	Event PaneEvent
}

// Type implements [Message].
func (*PolicyRequest) Type() MessageType { return TypePolicyRequest }

// Encode implements [Message].
func (m *PolicyRequest) Encode() ([]byte, error) {
	if m.RequestID == 0 {
		return nil, fmt.Errorf("%w: policy request without request id", ErrInvalidPayload)
	}
	event := m.Event
	switch event.Kind {
	case EventClipboard:
		event.RequestID = m.RequestID
	case EventNotification:
		event.RequestID = 0
	case EventTitle, EventIconTitle, EventBell, EventCWD, EventShellIntegration,
		EventPointerShape, EventFont, EventAgentStatus, EventImage, EventProgramStatus:
		return nil, fmt.Errorf("%w: %s is not a policy event", ErrInvalidPayload, event.Kind)
	}
	enc := &encBuf{}
	enc.u64(uint64(m.RequestID))
	if err := enc.paneEvent(&event); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodePolicyRequest decodes a POLICY_REQUEST payload.
func DecodePolicyRequest(payload []byte) (*PolicyRequest, error) {
	dec := newDecBuf(payload)
	m := &PolicyRequest{RequestID: RequestID(dec.u64())}
	m.Event = dec.paneEvent()
	if dec.err != nil {
		return nil, dec.err
	}
	if m.RequestID == 0 {
		dec.fail(fmt.Errorf("%w: policy request without request id", ErrInvalidPayload))
	}
	switch m.Event.Kind {
	case EventClipboard:
		if m.Event.RequestID != m.RequestID {
			dec.fail(fmt.Errorf("%w: policy request id %d does not match event id %d", ErrInvalidPayload, m.RequestID, m.Event.RequestID))
		}
	case EventNotification:
		if m.Event.RequestID != 0 {
			dec.fail(fmt.Errorf("%w: notification policy event carries a request id", ErrInvalidPayload))
		}
	case EventTitle, EventIconTitle, EventBell, EventCWD, EventShellIntegration,
		EventPointerShape, EventFont, EventAgentStatus, EventImage, EventProgramStatus:
		dec.fail(fmt.Errorf("%w: %s is not a policy event", ErrInvalidPayload, m.Event.Kind))
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// DecodeMessage decodes a payload for a registered message type. Types whose
// payload belongs to a later milestone return [ErrUnsupportedPayload]; an
// unregistered type returns [ErrUnknownMessage].
func DecodeMessage(messageType MessageType, payload []byte) (Message, error) {
	if uint64(len(payload))+MinFrameLen > uint64(MaxFrame) {
		return nil, fmt.Errorf("%w: payload %d exceeds max frame %d", ErrFrameTooLarge, uint64(len(payload))+MinFrameLen, MaxFrame)
	}
	switch messageType {
	case TypeHello:
		return DecodeHello(payload)
	case TypeHelloOK:
		return DecodeHelloOK(payload)
	case TypeListSessions:
		return DecodeListSessions(payload)
	case TypeCreateSession:
		return DecodeCreateSession(payload)
	case TypeCreateSessionEx:
		return DecodeCreateSessionEx(payload)
	case TypeListSessionMeta:
		return DecodeListSessionMeta(payload)
	case TypeRenameSession:
		return DecodeRenameSession(payload)
	case TypeListSessionProgram:
		return DecodeListSessionProgram(payload)
	case TypeDeleteSession:
		return DecodeDeleteSession(payload)
	case TypeAttach:
		return DecodeAttach(payload)
	case TypeDetach:
		return DecodeDetach(payload)
	case TypeCreateTab:
		return DecodeCreateTab(payload)
	case TypeSplitPane:
		return DecodeSplitPane(payload)
	case TypeClosePane:
		return DecodeClosePane(payload)
	case TypeCloseTab:
		return DecodeCloseTab(payload)
	case TypeSetRatio:
		return DecodeSetRatio(payload)
	case TypeSetActivePane:
		return DecodeSetActivePane(payload)
	case TypeSetActiveTab:
		return DecodeSetActiveTab(payload)
	case TypeSetController:
		return DecodeSetController(payload)
	case TypeSetPaneSize:
		return DecodeSetPaneSize(payload)
	case TypePaneInput:
		return DecodePaneInput(payload)
	case TypePaneFocus:
		return DecodePaneFocus(payload)
	case TypeSetQueryBaseline:
		return DecodeSetQueryBaseline(payload)
	case TypePaneScrollRequest:
		return DecodePaneScrollRequest(payload)
	case TypePolicyReply:
		return DecodePolicyReply(payload)
	case TypeShutdown:
		return DecodeShutdown(payload)
	case TypeSessionList:
		return DecodeSessionList(payload)
	case TypeAttached:
		return DecodeAttached(payload)
	case TypeTopology:
		return DecodeTopology(payload)
	case TypePaneChanged:
		return DecodePaneChanged(payload)
	case TypeSessionClosed:
		return DecodeSessionClosed(payload)
	case TypePaneFull:
		return DecodePaneFull(payload)
	case TypePaneDamage:
		return DecodePaneDamageUpdate(payload)
	case TypePaneRows:
		return DecodePaneRows(payload)
	case TypePaneState:
		return DecodePaneStateUpdate(payload)
	case TypePaneHistory:
		return DecodePaneHistoryReply(payload)
	case TypeEvent:
		return DecodeEvent(payload)
	case TypePolicyRequest:
		return DecodePolicyRequest(payload)
	case TypeError:
		return DecodeError(payload)
	case TypeSessionMetaList:
		return DecodeSessionMetaList(payload)
	case TypeSessionRenamed:
		return DecodeSessionRenamed(payload)
	case TypeSessionProgramList:
		return DecodeSessionProgramList(payload)
	case TypePaneProgram:
		return DecodePaneProgram(payload)
	case TypeWorkerInit:
		return DecodeWorkerInit(payload)
	case TypeWorkerReady:
		return DecodeWorkerReady(payload)
	case TypeWorkerInput:
		return DecodeWorkerInput(payload)
	case TypeWorkerResize:
		return DecodeWorkerResize(payload)
	case TypeWorkerSnapshotRequest:
		return DecodeWorkerSnapshotRequest(payload)
	case TypeWorkerHistoryRequest:
		return DecodeWorkerHistoryRequest(payload)
	case TypeWorkerPolicyReply:
		return DecodeWorkerPolicyReply(payload)
	case TypeWorkerSetInterest:
		return DecodeWorkerSetInterest(payload)
	case TypeWorkerShutdown:
		return DecodeWorkerShutdown(payload)
	case TypeWorkerFull:
		return DecodeWorkerFull(payload)
	case TypeWorkerDamage:
		return DecodeWorkerDamage(payload)
	case TypeWorkerRows:
		return DecodeWorkerRows(payload)
	case TypeWorkerState:
		return DecodeWorkerState(payload)
	case TypeWorkerEvent:
		return DecodeWorkerEvent(payload)
	case TypeWorkerExit:
		return DecodeWorkerExit(payload)
	case TypeWorkerError:
		return DecodeWorkerError(payload)
	case TypeWorkerFatal:
		return DecodeWorkerFatal(payload)
	case TypeWorkerPreviewRequest:
		return DecodeWorkerPreviewRequest(payload)
	case TypeWorkerPreview:
		return DecodeWorkerPreview(payload)
	case TypeWorkerProgram:
		return DecodeWorkerProgram(payload)
	case TypeWorkerQueryBaseline:
		return DecodeWorkerQueryBaseline(payload)
	case TypeWorkerQuiesce:
		return DecodeWorkerQuiesce(payload)
	case TypeWorkerQuiesced:
		return DecodeWorkerQuiesced(payload)
	case TypeWorkerAdopt:
		return DecodeWorkerAdopt(payload)
	case TypeWorkerAdopted:
		return DecodeWorkerAdopted(payload)
	case TypeWorkerResume:
		return DecodeWorkerResume(payload)
	case TypeWorkerPing:
		return DecodeWorkerPing(payload)
	case TypeWorkerPong:
		return DecodeWorkerPong(payload)
	case TypeHandoff:
		return DecodeHandoff(payload)
	case TypeHandoffRequest:
		return DecodeHandoffRequest(payload)
	case TypeHandoffState:
		return DecodeHandoffState(payload)
	case TypeHandoffAck:
		return DecodeHandoffAck(payload)
	case TypeHandoffAbort:
		return DecodeHandoffAbort(payload)
	case TypeGetSessionConfig:
		return DecodeGetSessionConfig(payload)
	case TypeSessionConfig:
		return DecodeSessionConfig(payload)
	case TypeWorkerSetScrollback:
		return DecodeWorkerSetScrollback(payload)
	case TypeFilePut:
		return DecodeFilePut(payload)
	case TypeFileGet:
		return DecodeFileGet(payload)
	case TypeFileBegin:
		return DecodeFileBegin(payload)
	case TypeFileData:
		return DecodeFileData(payload)
	case TypeFileAck:
		return DecodeFileAck(payload)
	case TypeMovePane:
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedPayload, messageType)
	case MessageInvalid:
		return nil, fmt.Errorf("%w: %d", ErrUnknownMessage, uint8(messageType))
	default:
		return nil, fmt.Errorf("%w: %d", ErrUnknownMessage, uint8(messageType))
	}
}

// GetSessionConfig asks for the resolved worker config of a session. It is
// gated by session-config version 2.
type GetSessionConfig struct {
	SessionID SessionID
}

// Type implements [Message].
func (*GetSessionConfig) Type() MessageType { return TypeGetSessionConfig }

// Encode implements [Message].
func (m *GetSessionConfig) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.SessionID))
	return enc.bounded()
}

// DecodeGetSessionConfig decodes a GET_SESSION_CONFIG payload.
func DecodeGetSessionConfig(payload []byte) (*GetSessionConfig, error) {
	dec := newDecBuf(payload)
	m := &GetSessionConfig{SessionID: SessionID(dec.u64())}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// SessionConfig is the resolved config a new pane in the session would use.
type SessionConfig struct {
	SessionID SessionID
	Config    WorkerSessionConfig
}

// Type implements [Message].
func (*SessionConfig) Type() MessageType { return TypeSessionConfig }

// Encode implements [Message].
func (m *SessionConfig) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.SessionID))
	if err := enc.workerSessionConfig(&m.Config); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodeSessionConfig decodes a SESSION_CONFIG payload.
func DecodeSessionConfig(payload []byte) (*SessionConfig, error) {
	dec := newDecBuf(payload)
	m := &SessionConfig{SessionID: SessionID(dec.u64()), Config: dec.workerSessionConfig()}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}
