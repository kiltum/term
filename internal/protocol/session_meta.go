package protocol

import "fmt"

// Session metadata messages back the "session-metadata" feature. They are
// additive: a core that does not advertise the feature never receives them, and
// a client that does not advertise it never has them sent.
//
// The baseline SESSION_LIST summary stays frozen. These messages carry the
// identification data a picker or `term ls` needs: the active pane's title and
// working directory, the current session name, and an optional bounded preview
// of the active pane's visible grid.

// Bounds applied to session metadata and previews.
const (
	// MaxPreviewCols is the largest preview sample width in cells.
	MaxPreviewCols = 160
	// MaxPreviewRows is the largest preview sample height in rows.
	MaxPreviewRows = 64
	// minSessionMetaBytes adds the active pane, two empty strings and the
	// preview presence byte to a session summary.
	minSessionMetaBytes = minSessionSummaryBytes + 8 + 4 + 4 + 1
)

// ListSessionMeta requests session metadata. With non-zero Cols and Rows the
// core also includes a sampled preview of each session's active pane.
type ListSessionMeta struct {
	// Cols and Rows bound the preview sample. Zero asks for metadata only.
	Cols, Rows uint16
}

// Type implements [Message].
func (*ListSessionMeta) Type() MessageType { return TypeListSessionMeta }

// Encode implements [Message].
func (m *ListSessionMeta) Encode() ([]byte, error) {
	if m.Cols > MaxPreviewCols || m.Rows > MaxPreviewRows {
		return nil, fmt.Errorf("%w: preview size %dx%d exceeds %dx%d",
			ErrInvalidPayload, m.Cols, m.Rows, MaxPreviewCols, MaxPreviewRows)
	}
	enc := &encBuf{}
	enc.u16(m.Cols)
	enc.u16(m.Rows)
	return enc.b, nil
}

// DecodeListSessionMeta decodes a LIST_SESSION_META payload.
func DecodeListSessionMeta(payload []byte) (*ListSessionMeta, error) {
	dec := newDecBuf(payload)
	m := &ListSessionMeta{Cols: dec.u16(), Rows: dec.u16()}
	if dec.err != nil {
		return nil, dec.err
	}
	if m.Cols > MaxPreviewCols || m.Rows > MaxPreviewRows {
		return nil, fmt.Errorf("%w: preview size %dx%d exceeds %dx%d",
			ErrInvalidPayload, m.Cols, m.Rows, MaxPreviewCols, MaxPreviewRows)
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// SessionMeta is one session's identification data.
type SessionMeta struct {
	// Summary is the baseline summary of the same session.
	Summary SessionSummary
	// ActivePane is the pane whose title, directory and preview are reported,
	// or zero when the session has no pane.
	ActivePane PaneID
	// Title is the active pane's terminal title (OSC 0/2), sanitized and
	// bounded by the core.
	Title string
	// CWD is the active pane's working directory (OSC 7), sanitized and
	// bounded by the core.
	CWD string
	// Preview is the optional sampled visible grid of ActivePane.
	Preview *SessionPreview
}

// SessionPreview is a bounded sample of one pane's visible grid. It is a
// terminal-state preview, not a bitmap: clients render it with their own fonts
// and theme.
type SessionPreview struct {
	// PaneID is the sampled pane.
	PaneID PaneID
	// Cols and Rows are the sample dimensions in cells.
	Cols, Rows uint16
	// Lines holds every sample row in order; Index is the row position.
	Lines []CellRow
	// Clusters holds the text for every non-zero cluster id in Rows.
	Clusters map[uint32]string
}

// SessionMetaList is the core's reply to LIST_SESSION_META.
type SessionMetaList struct {
	// Sessions holds the metadata entries.
	Sessions []SessionMeta
	// CoreGeneration identifies the core epoch that produced this list.
	// Session ids are per-epoch counters, so an id from an older epoch can
	// name a different session after the core restarts. It is zero when the
	// peer negotiated session-metadata v1 (or an old core answered): the
	// guard is disabled then. Sent as a trailing u64 only when non-zero, so
	// v1 decoders never see it.
	CoreGeneration uint64
}

// Type implements [Message].
func (*SessionMetaList) Type() MessageType { return TypeSessionMetaList }

// Encode implements [Message].
func (m *SessionMetaList) Encode() ([]byte, error) {
	if len(m.Sessions) > MaxSessions {
		return nil, fmt.Errorf("%w: session count %d exceeds %d", ErrInvalidPayload, len(m.Sessions), MaxSessions)
	}
	enc := &encBuf{}
	enc.u16(uint16(len(m.Sessions)))
	for i := range m.Sessions {
		if err := enc.sessionMeta(&m.Sessions[i]); err != nil {
			return nil, err
		}
	}
	if m.CoreGeneration != 0 {
		enc.u64(m.CoreGeneration)
	}
	return enc.bounded()
}

// DecodeSessionMetaList decodes a SESSION_META_LIST payload.
func DecodeSessionMetaList(payload []byte) (*SessionMetaList, error) {
	dec := newDecBuf(payload)
	n := int(dec.u16())
	if dec.err != nil {
		return nil, dec.err
	}
	if n > MaxSessions {
		return nil, fmt.Errorf("%w: session count %d exceeds %d", ErrInvalidPayload, n, MaxSessions)
	}
	if n > (len(dec.b)-dec.off)/minSessionMetaBytes {
		return nil, fmt.Errorf("%w: session count %d exceeds remaining bytes", ErrInvalidPayload, n)
	}
	m := &SessionMetaList{}
	if n > 0 {
		m.Sessions = make([]SessionMeta, 0, n)
	}
	for i := 0; i < n; i++ {
		meta := dec.sessionMeta()
		if dec.err != nil {
			return nil, dec.err
		}
		m.Sessions = append(m.Sessions, meta)
	}
	// session-metadata v2 appends the core generation. An exact v1 payload
	// has no trailing bytes; anything else is an error.
	if len(dec.b)-dec.off == 8 {
		m.CoreGeneration = dec.u64()
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// sessionMeta appends one entry.
func (e *encBuf) sessionMeta(m *SessionMeta) error {
	if err := e.sessionSummary(&m.Summary); err != nil {
		return err
	}
	e.u64(uint64(m.ActivePane))
	if err := e.strLimit(m.Title, MaxTitleLen); err != nil {
		return err
	}
	if err := e.strLimit(m.CWD, MaxPathLen); err != nil {
		return err
	}
	e.boolean(m.Preview != nil)
	if m.Preview != nil {
		return e.sessionPreview(m.Preview)
	}
	return nil
}

// sessionMeta reads one entry.
func (d *decBuf) sessionMeta() SessionMeta {
	var m SessionMeta
	m.Summary = d.sessionSummary()
	if d.err != nil {
		return SessionMeta{}
	}
	m.ActivePane = PaneID(d.u64())
	m.Title = d.str(MaxTitleLen)
	m.CWD = d.str(MaxPathLen)
	if d.boolean() {
		p := d.sessionPreview()
		if d.err != nil {
			return SessionMeta{}
		}
		m.Preview = &p
	}
	return m
}

// sessionPreview appends one sampled grid.
func (e *encBuf) sessionPreview(p *SessionPreview) error {
	if p.Cols > MaxPreviewCols || p.Rows > MaxPreviewRows {
		return fmt.Errorf("%w: preview size %dx%d exceeds %dx%d",
			ErrInvalidPayload, p.Cols, p.Rows, MaxPreviewCols, MaxPreviewRows)
	}
	if len(p.Lines) > int(p.Rows) {
		return fmt.Errorf("%w: preview row count %d exceeds %d", ErrInvalidPayload, len(p.Lines), p.Rows)
	}
	for i := range p.Lines {
		if p.Lines[i].Index != uint16(i) {
			return fmt.Errorf("%w: preview row %d has index %d", ErrInvalidPayload, i, p.Lines[i].Index)
		}
		if len(p.Lines[i].Cells) > int(p.Cols) {
			return fmt.Errorf("%w: preview row %d has %d cells, want at most %d",
				ErrInvalidPayload, i, len(p.Lines[i].Cells), p.Cols)
		}
	}
	e.u64(uint64(p.PaneID))
	e.u16(p.Cols)
	e.u16(p.Rows)
	if err := e.clusters(p.Clusters); err != nil {
		return err
	}
	e.u16(uint16(len(p.Lines)))
	for i := range p.Lines {
		if err := e.cellRow(p.Lines[i]); err != nil {
			return err
		}
	}
	return nil
}

// sessionPreview reads one sampled grid.
func (d *decBuf) sessionPreview() SessionPreview {
	var p SessionPreview
	p.PaneID = PaneID(d.u64())
	p.Cols = d.u16()
	p.Rows = d.u16()
	p.Clusters = d.clusters()
	count := int(d.u16())
	if d.err != nil {
		return SessionPreview{}
	}
	if p.Cols > MaxPreviewCols || p.Rows > MaxPreviewRows {
		d.fail(fmt.Errorf("%w: preview size %dx%d exceeds %dx%d",
			ErrInvalidPayload, p.Cols, p.Rows, MaxPreviewCols, MaxPreviewRows))
		return SessionPreview{}
	}
	if count > int(p.Rows) || count > MaxRowsPerMessage {
		d.fail(fmt.Errorf("%w: preview row count %d", ErrInvalidPayload, count))
		return SessionPreview{}
	}
	if count > (len(d.b)-d.off)/minRowBytes {
		d.fail(fmt.Errorf("%w: preview row count %d exceeds remaining bytes", ErrInvalidPayload, count))
		return SessionPreview{}
	}
	if count > 0 {
		p.Lines = make([]CellRow, 0, count)
	}
	for i := 0; i < count; i++ {
		row := d.cellRow()
		if d.err != nil {
			return SessionPreview{}
		}
		if row.Index != uint16(i) {
			d.fail(fmt.Errorf("%w: preview row %d has index %d", ErrInvalidPayload, i, row.Index))
			return SessionPreview{}
		}
		if len(row.Cells) > int(p.Cols) {
			d.fail(fmt.Errorf("%w: preview row %d has %d cells, want at most %d",
				ErrInvalidPayload, i, len(row.Cells), p.Cols))
			return SessionPreview{}
		}
		p.Lines = append(p.Lines, row)
	}
	d.validateCells(p.Lines, p.Clusters, nil)
	if d.err != nil {
		return SessionPreview{}
	}
	return p
}

// RenameSession changes a session's display name. It is metadata only: it never
// touches panes, PTYs or terminal state.
type RenameSession struct {
	// SessionID is the session to rename.
	SessionID SessionID
	// Name is the new display name.
	Name string
}

// Type implements [Message].
func (*RenameSession) Type() MessageType { return TypeRenameSession }

// Encode implements [Message].
func (m *RenameSession) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.SessionID))
	if err := enc.name(m.Name); err != nil {
		return nil, err
	}
	return enc.b, nil
}

// DecodeRenameSession decodes a RENAME_SESSION payload.
func DecodeRenameSession(payload []byte) (*RenameSession, error) {
	dec := newDecBuf(payload)
	m := &RenameSession{SessionID: SessionID(dec.u64()), Name: dec.name()}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// SessionRenamed reports a session's new display name. It is broadcast to every
// client that negotiated the session-metadata feature so open pickers and
// listings can update.
type SessionRenamed struct {
	// SessionID is the renamed session.
	SessionID SessionID
	// Name is the new display name.
	Name string
}

// Type implements [Message].
func (*SessionRenamed) Type() MessageType { return TypeSessionRenamed }

// Encode implements [Message].
func (m *SessionRenamed) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.SessionID))
	if err := enc.name(m.Name); err != nil {
		return nil, err
	}
	return enc.b, nil
}

// DecodeSessionRenamed decodes a SESSION_RENAMED payload.
func DecodeSessionRenamed(payload []byte) (*SessionRenamed, error) {
	dec := newDecBuf(payload)
	m := &SessionRenamed{SessionID: SessionID(dec.u64()), Name: dec.name()}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// WorkerPreviewRequest asks a worker for a sampled visible-grid preview. The
// request id is echoed in the WORKER_PREVIEW reply.
type WorkerPreviewRequest struct {
	// PaneID is the pane to sample.
	PaneID PaneID
	// RequestID correlates the WORKER_PREVIEW reply.
	RequestID RequestID
	// Cols and Rows bound the sample size in cells.
	Cols, Rows uint16
}

// Type implements [Message].
func (*WorkerPreviewRequest) Type() MessageType { return TypeWorkerPreviewRequest }

// Encode implements [Message].
func (m *WorkerPreviewRequest) Encode() ([]byte, error) {
	if m.Cols < 1 || m.Cols > MaxPreviewCols || m.Rows < 1 || m.Rows > MaxPreviewRows {
		return nil, fmt.Errorf("%w: preview size %dx%d", ErrInvalidPayload, m.Cols, m.Rows)
	}
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	enc.u64(uint64(m.RequestID))
	enc.u16(m.Cols)
	enc.u16(m.Rows)
	return enc.b, nil
}

// DecodeWorkerPreviewRequest decodes a WORKER_PREVIEW_REQUEST payload.
func DecodeWorkerPreviewRequest(payload []byte) (*WorkerPreviewRequest, error) {
	dec := newDecBuf(payload)
	m := &WorkerPreviewRequest{
		PaneID:    PaneID(dec.u64()),
		RequestID: RequestID(dec.u64()),
		Cols:      dec.u16(),
		Rows:      dec.u16(),
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if m.Cols < 1 || m.Cols > MaxPreviewCols || m.Rows < 1 || m.Rows > MaxPreviewRows {
		return nil, fmt.Errorf("%w: preview size %dx%d", ErrInvalidPayload, m.Cols, m.Rows)
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// WorkerPreview is a worker's sampled visible-grid reply.
type WorkerPreview struct {
	// PaneID is the sampled pane.
	PaneID PaneID
	// RequestID matches the request.
	RequestID RequestID
	// Preview is the sampled grid.
	Preview SessionPreview
}

// Type implements [Message].
func (*WorkerPreview) Type() MessageType { return TypeWorkerPreview }

// Encode implements [Message].
func (m *WorkerPreview) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	enc.u64(uint64(m.RequestID))
	if err := enc.sessionPreview(&m.Preview); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodeWorkerPreview decodes a WORKER_PREVIEW payload.
func DecodeWorkerPreview(payload []byte) (*WorkerPreview, error) {
	dec := newDecBuf(payload)
	m := &WorkerPreview{PaneID: PaneID(dec.u64()), RequestID: RequestID(dec.u64())}
	m.Preview = dec.sessionPreview()
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}
