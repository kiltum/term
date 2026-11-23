package protocol

import (
	"fmt"

	"github.com/kiltum/term/vt"
)

// OSC 7501 program-status messages. The feature "program-status" gates the
// event kind and the aggregate listing; the record model is defined in
// docs/reference/osc-7501-program-status.md and ADR 0018.

// Bounds applied to program-status text on the wire. They are the OSC 7501
// decoded limits; byte caps are the worst-case UTF-8 encoding of the rune
// limits.
const (
	// MaxProgramIDLen bounds a record path.
	MaxProgramIDLen = 128
	// MaxProgramKindLen bounds a blocked kind.
	MaxProgramKindLen = 16
	// MaxProgramAppLen bounds an app identifier.
	MaxProgramAppLen = 32
	// MaxProgramTitleLen bounds a decoded title in bytes.
	MaxProgramTitleLen = 1024
	// MaxProgramMsgLen bounds a decoded message in bytes.
	MaxProgramMsgLen = 8192
	// MaxProgramRecords bounds one terminal's record set.
	MaxProgramRecords = 256
)

// Minimum encoded sizes used to bound a declared program list count by the
// bytes that remain before allocating a slice for it.
const (
	// minSessionProgramBytes is a session id, state fields, four empty strings
	// and five counters.
	minSessionProgramBytes = 8 + 1 + 1 + 4 + 4 + 4 + 4 + 5*4
	// minProgramStatusBytes is the state, cleared flag, progress and five
	// empty strings.
	minProgramStatusBytes = 1 + 1 + 4 + 5*4
)

// ProgramStatus is one wire program-status change. It mirrors vt.ProgramStatus
// but validates its own bounds, so a decoder never trusts a peer's field.
type ProgramStatus struct {
	// ID is the record path; empty is the root.
	ID string
	// State is idle..error, or zero for a clear.
	State vt.ProgramState
	// Kind is permission, question or auth for a blocked record.
	Kind string
	// Progress is 0-100, or -1 when indeterminate.
	Progress int
	// App is the stable program identifier.
	App string
	// Title and Msg are display text already stripped of controls by the
	// worker.
	Title string
	Msg   string
	// Cleared marks a removal of ID and its descendants; an empty ID removes
	// every record.
	Cleared bool
}

// validProgramStatus checks the invariants both directions share.
func validProgramStatus(p *ProgramStatus) error {
	if p == nil {
		return fmt.Errorf("%w: nil program status", ErrInvalidPayload)
	}
	if p.State > vt.ProgramError {
		return fmt.Errorf("%w: program state %d", ErrInvalidPayload, p.State)
	}
	if !p.Cleared && p.State == vt.ProgramStateUnknown {
		return fmt.Errorf("%w: program status without a state", ErrInvalidPayload)
	}
	if p.Progress < -1 || p.Progress > 100 {
		return fmt.Errorf("%w: program progress %d", ErrInvalidPayload, p.Progress)
	}
	if p.Cleared {
		return nil
	}
	if len(p.ID) > MaxProgramIDLen || len(p.Kind) > MaxProgramKindLen ||
		len(p.App) > MaxProgramAppLen || len(p.Title) > MaxProgramTitleLen ||
		len(p.Msg) > MaxProgramMsgLen {
		return fmt.Errorf("%w: program status text is too long", ErrInvalidPayload)
	}
	if p.Kind != "" && p.Kind != "permission" && p.Kind != "question" && p.Kind != "auth" {
		return fmt.Errorf("%w: program kind %q", ErrInvalidPayload, p.Kind)
	}
	return nil
}

// programStatus appends one change.
func (e *encBuf) programStatus(p *ProgramStatus) error {
	if err := validProgramStatus(p); err != nil {
		return err
	}
	e.u8(uint8(p.State))
	e.boolean(p.Cleared)
	e.i32(int32(p.Progress))
	for _, s := range []struct {
		value string
		limit int
	}{
		{p.ID, MaxProgramIDLen},
		{p.Kind, MaxProgramKindLen},
		{p.App, MaxProgramAppLen},
		{p.Title, MaxProgramTitleLen},
		{p.Msg, MaxProgramMsgLen},
	} {
		if err := e.strLimit(s.value, s.limit); err != nil {
			return err
		}
	}
	return nil
}

// programStatus reads one change.
func (d *decBuf) programStatus() *ProgramStatus {
	p := &ProgramStatus{
		State:    vt.ProgramState(d.u8()),
		Cleared:  d.boolean(),
		Progress: int(d.i32()),
	}
	p.ID = d.str(MaxProgramIDLen)
	p.Kind = d.str(MaxProgramKindLen)
	p.App = d.str(MaxProgramAppLen)
	p.Title = d.str(MaxProgramTitleLen)
	p.Msg = d.str(MaxProgramMsgLen)
	if d.err != nil {
		return nil
	}
	if err := validProgramStatus(p); err != nil {
		d.fail(err)
		return nil
	}
	return p
}

// ListSessionProgram requests a program-status aggregate per session. It takes
// no fields; the reply is SESSION_PROGRAM_LIST.
type ListSessionProgram struct{}

// Type implements [Message].
func (*ListSessionProgram) Type() MessageType { return TypeListSessionProgram }

// Encode implements [Message].
func (*ListSessionProgram) Encode() ([]byte, error) { return nil, nil }

// DecodeListSessionProgram decodes an empty LIST_SESSION_PROGRAM payload.
func DecodeListSessionProgram(payload []byte) (*ListSessionProgram, error) {
	if err := newDecBuf(payload).finish(); err != nil {
		return nil, err
	}
	return &ListSessionProgram{}, nil
}

// SessionProgram is one session's aggregate program status. HasState is false
// when the session has no records; State, Kind, App, Title and Msg then come
// from the most urgent record (blocked > error > working > done > idle).
type SessionProgram struct {
	// SessionID identifies the session.
	SessionID SessionID
	// HasState reports whether any record exists.
	HasState bool
	// State is the most urgent state.
	State vt.ProgramState
	// Kind, App, Title and Msg describe the most urgent record.
	Kind  string
	App   string
	Title string
	Msg   string
	// Idle, Working, Done, Blocked and Error are record counts.
	Idle, Working, Done, Blocked, Error uint32
}

// SessionProgramList is the reply to LIST_SESSION_PROGRAM.
type SessionProgramList struct {
	// Sessions holds one aggregate per session.
	Sessions []SessionProgram
}

// Type implements [Message].
func (*SessionProgramList) Type() MessageType { return TypeSessionProgramList }

// Encode implements [Message].
func (m *SessionProgramList) Encode() ([]byte, error) {
	if len(m.Sessions) > MaxSessions {
		return nil, fmt.Errorf("%w: session count %d exceeds %d", ErrInvalidPayload, len(m.Sessions), MaxSessions)
	}
	enc := &encBuf{}
	enc.u16(uint16(len(m.Sessions)))
	for i := range m.Sessions {
		if err := enc.sessionProgram(&m.Sessions[i]); err != nil {
			return nil, err
		}
	}
	return enc.bounded()
}

// DecodeSessionProgramList decodes a SESSION_PROGRAM_LIST payload.
func DecodeSessionProgramList(payload []byte) (*SessionProgramList, error) {
	dec := newDecBuf(payload)
	n := int(dec.u16())
	if dec.err != nil {
		return nil, dec.err
	}
	if n > MaxSessions {
		return nil, fmt.Errorf("%w: session count %d exceeds %d", ErrInvalidPayload, n, MaxSessions)
	}
	if n > (len(dec.b)-dec.off)/minSessionProgramBytes {
		return nil, fmt.Errorf("%w: session count %d exceeds remaining bytes", ErrInvalidPayload, n)
	}
	m := &SessionProgramList{}
	if n > 0 {
		m.Sessions = make([]SessionProgram, 0, n)
	}
	for i := 0; i < n; i++ {
		s := dec.sessionProgram()
		if dec.err != nil {
			return nil, dec.err
		}
		m.Sessions = append(m.Sessions, s)
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

func (e *encBuf) sessionProgram(s *SessionProgram) error {
	if s.State > vt.ProgramError {
		return fmt.Errorf("%w: program state %d", ErrInvalidPayload, s.State)
	}
	if err := validateProgramAggregate(s); err != nil {
		return err
	}
	e.u64(uint64(s.SessionID))
	e.boolean(s.HasState)
	e.u8(uint8(s.State))
	for _, text := range []struct {
		value string
		limit int
	}{
		{s.Kind, MaxProgramKindLen},
		{s.App, MaxProgramAppLen},
		{s.Title, MaxProgramTitleLen},
		{s.Msg, MaxProgramMsgLen},
	} {
		if err := e.strLimit(text.value, text.limit); err != nil {
			return err
		}
	}
	for _, count := range []uint32{s.Idle, s.Working, s.Done, s.Blocked, s.Error} {
		e.u32(count)
	}
	return nil
}

func (d *decBuf) sessionProgram() SessionProgram {
	s := SessionProgram{
		SessionID: SessionID(d.u64()),
		HasState:  d.boolean(),
		State:     vt.ProgramState(d.u8()),
	}
	s.Kind = d.str(MaxProgramKindLen)
	s.App = d.str(MaxProgramAppLen)
	s.Title = d.str(MaxProgramTitleLen)
	s.Msg = d.str(MaxProgramMsgLen)
	s.Idle = d.u32()
	s.Working = d.u32()
	s.Done = d.u32()
	s.Blocked = d.u32()
	s.Error = d.u32()
	if d.err != nil {
		return SessionProgram{}
	}
	if err := validateProgramAggregate(&s); err != nil {
		d.fail(err)
		return SessionProgram{}
	}
	return s
}

func validateProgramAggregate(s *SessionProgram) error {
	if s.State > vt.ProgramError {
		return fmt.Errorf("%w: program state %d", ErrInvalidPayload, s.State)
	}
	if !s.HasState && s.State != vt.ProgramStateUnknown {
		return fmt.Errorf("%w: aggregate without HasState carries state %d", ErrInvalidPayload, s.State)
	}
	if s.HasState && s.State == vt.ProgramStateUnknown {
		return fmt.Errorf("%w: aggregate with HasState has no state", ErrInvalidPayload)
	}
	if s.Kind != "" && s.Kind != "permission" && s.Kind != "question" && s.Kind != "auth" {
		return fmt.Errorf("%w: program kind %q", ErrInvalidPayload, s.Kind)
	}
	if len(s.Kind) > MaxProgramKindLen || len(s.App) > MaxProgramAppLen ||
		len(s.Title) > MaxProgramTitleLen || len(s.Msg) > MaxProgramMsgLen {
		return fmt.Errorf("%w: program aggregate text is too long", ErrInvalidPayload)
	}
	return nil
}

// PaneProgram replaces a pane's whole program-status record set. Full-state
// messages avoid per-report event floods and make attach replay atomic: a
// client applies a message only when its Seq is newer than the last one it saw.
type PaneProgram struct {
	// PaneID is the pane whose records changed.
	PaneID PaneID
	// Seq is the core's monotonic per-pane sequence for this state.
	Seq uint64
	// Records is the complete current record set; empty clears the pane.
	Records []ProgramStatus
}

// Type implements [Message].
func (*PaneProgram) Type() MessageType { return TypePaneProgram }

// Encode implements [Message].
func (m *PaneProgram) Encode() ([]byte, error) {
	return encodeProgramState(m.PaneID, m.Seq, m.Records)
}

// DecodePaneProgram decodes a PANE_PROGRAM payload.
func DecodePaneProgram(payload []byte) (*PaneProgram, error) {
	pane, seq, records, err := decodeProgramState(payload)
	if err != nil {
		return nil, err
	}
	return &PaneProgram{PaneID: pane, Seq: seq, Records: records}, nil
}

// WorkerProgram replaces a pane's full record set in the core cache.
type WorkerProgram struct {
	PaneID  PaneID
	Seq     uint64
	Records []ProgramStatus
}

// Type implements [Message].
func (*WorkerProgram) Type() MessageType { return TypeWorkerProgram }

// Encode implements [Message].
func (m *WorkerProgram) Encode() ([]byte, error) {
	return encodeProgramState(m.PaneID, m.Seq, m.Records)
}

// DecodeWorkerProgram decodes a WORKER_PROGRAM payload.
func DecodeWorkerProgram(payload []byte) (*WorkerProgram, error) {
	pane, seq, records, err := decodeProgramState(payload)
	if err != nil {
		return nil, err
	}
	return &WorkerProgram{PaneID: pane, Seq: seq, Records: records}, nil
}

func encodeProgramState(pane PaneID, seq uint64, records []ProgramStatus) ([]byte, error) {
	if len(records) > MaxProgramRecords {
		return nil, fmt.Errorf("%w: program record count %d exceeds %d", ErrInvalidPayload, len(records), MaxProgramRecords)
	}
	enc := &encBuf{}
	enc.u64(uint64(pane))
	enc.u64(seq)
	enc.u16(uint16(len(records)))
	for i := range records {
		if err := enc.programStatus(&records[i]); err != nil {
			return nil, err
		}
	}
	return enc.bounded()
}

func decodeProgramState(payload []byte) (PaneID, uint64, []ProgramStatus, error) {
	dec := newDecBuf(payload)
	pane := PaneID(dec.u64())
	seq := dec.u64()
	count := int(dec.u16())
	if dec.err != nil {
		return 0, 0, nil, dec.err
	}
	if count > MaxProgramRecords {
		return 0, 0, nil, fmt.Errorf("%w: program record count %d exceeds %d", ErrInvalidPayload, count, MaxProgramRecords)
	}
	if count > (len(dec.b)-dec.off)/minProgramStatusBytes {
		return 0, 0, nil, fmt.Errorf("%w: program record count %d exceeds remaining bytes", ErrInvalidPayload, count)
	}
	var records []ProgramStatus
	if count > 0 {
		records = make([]ProgramStatus, 0, count)
	}
	for i := 0; i < count; i++ {
		rec := dec.programStatus()
		if dec.err != nil {
			return 0, 0, nil, dec.err
		}
		records = append(records, *rec)
	}
	if err := dec.finish(); err != nil {
		return 0, 0, nil, err
	}
	return pane, seq, records, nil
}
