package protocol

// Worker quiesce/adopt messages used by the graceful core handoff (ADR 0020).
// A core quiesces every worker before a new core takes over its channel, so the
// new reader starts on a frame boundary. Generation is an opaque handoff id;
// a worker ignores a message from an older generation.

// WorkerQuiesce asks a worker to stop writing after its current frame.
type WorkerQuiesce struct {
	Generation uint64
}

// Type implements [Message].
func (*WorkerQuiesce) Type() MessageType { return TypeWorkerQuiesce }

// Encode implements [Message].
func (m *WorkerQuiesce) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(m.Generation)
	return enc.bounded()
}

// DecodeWorkerQuiesce decodes a WORKER_QUIESCE payload.
func DecodeWorkerQuiesce(payload []byte) (*WorkerQuiesce, error) {
	dec := newDecBuf(payload)
	m := &WorkerQuiesce{Generation: dec.u64()}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// WorkerQuiesced acknowledges that the worker stopped writing at a frame
// boundary.
type WorkerQuiesced struct {
	Generation uint64
}

// Type implements [Message].
func (*WorkerQuiesced) Type() MessageType { return TypeWorkerQuiesced }

// Encode implements [Message].
func (m *WorkerQuiesced) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(m.Generation)
	return enc.bounded()
}

// DecodeWorkerQuiesced decodes a WORKER_QUIESCED payload.
func DecodeWorkerQuiesced(payload []byte) (*WorkerQuiesced, error) {
	dec := newDecBuf(payload)
	m := &WorkerQuiesced{Generation: dec.u64()}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// WorkerAdopt transfers a quiesced worker to a new core. The worker keeps its
// PTY and screen; only the peer, limits and feature set change.
type WorkerAdopt struct {
	Generation uint64
	Major      uint16
	Minor      uint16
	Features   []Feature
	Limits     Limits
}

// Type implements [Message].
func (*WorkerAdopt) Type() MessageType { return TypeWorkerAdopt }

// Encode implements [Message].
func (m *WorkerAdopt) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(m.Generation)
	enc.u16(m.Major)
	enc.u16(m.Minor)
	if err := enc.features(m.Features); err != nil {
		return nil, err
	}
	enc.limits(m.Limits)
	return enc.bounded()
}

// DecodeWorkerAdopt decodes a WORKER_ADOPT payload.
func DecodeWorkerAdopt(payload []byte) (*WorkerAdopt, error) {
	dec := newDecBuf(payload)
	m := &WorkerAdopt{
		Generation: dec.u64(),
		Major:      dec.u16(),
		Minor:      dec.u16(),
		Features:   dec.features(),
		Limits:     dec.limits(),
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// WorkerAdopted acknowledges adoption; the worker resumes its output stream.
type WorkerAdopted struct {
	Generation uint64
	PaneID     PaneID
}

// Type implements [Message].
func (*WorkerAdopted) Type() MessageType { return TypeWorkerAdopted }

// Encode implements [Message].
func (m *WorkerAdopted) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(m.Generation)
	enc.u64(uint64(m.PaneID))
	return enc.bounded()
}

// DecodeWorkerAdopted decodes a WORKER_ADOPTED payload.
func DecodeWorkerAdopted(payload []byte) (*WorkerAdopted, error) {
	dec := newDecBuf(payload)
	m := &WorkerAdopted{Generation: dec.u64(), PaneID: PaneID(dec.u64())}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// WorkerResume cancels a quiesce after an aborted handoff.
type WorkerResume struct {
	Generation uint64
}

// Type implements [Message].
func (*WorkerResume) Type() MessageType { return TypeWorkerResume }

// Encode implements [Message].
func (m *WorkerResume) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(m.Generation)
	return enc.bounded()
}

// DecodeWorkerResume decodes a WORKER_RESUME payload.
func DecodeWorkerResume(payload []byte) (*WorkerResume, error) {
	dec := newDecBuf(payload)
	m := &WorkerResume{Generation: dec.u64()}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// WorkerPing is a liveness probe from the core.
type WorkerPing struct {
	Sequence uint64
}

// Type implements [Message].
func (*WorkerPing) Type() MessageType { return TypeWorkerPing }

// Encode implements [Message].
func (m *WorkerPing) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(m.Sequence)
	return enc.bounded()
}

// DecodeWorkerPing decodes a WORKER_PING payload.
func DecodeWorkerPing(payload []byte) (*WorkerPing, error) {
	dec := newDecBuf(payload)
	m := &WorkerPing{Sequence: dec.u64()}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// WorkerPong answers a WorkerPing.
type WorkerPong struct {
	Sequence uint64
}

// Type implements [Message].
func (*WorkerPong) Type() MessageType { return TypeWorkerPong }

// Encode implements [Message].
func (m *WorkerPong) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(m.Sequence)
	return enc.bounded()
}

// DecodeWorkerPong decodes a WORKER_PONG payload.
func DecodeWorkerPong(payload []byte) (*WorkerPong, error) {
	dec := newDecBuf(payload)
	m := &WorkerPong{Sequence: dec.u64()}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// Handoff tells attached clients that the core is being replaced. Clients
// reconnect and reattach; the session survives in the adopted workers.
type Handoff struct {
	// RetryAfterMS is the suggested reconnect delay.
	RetryAfterMS uint32
	// Reason is a short diagnostic (for example "core update").
	Reason string
}

// Type implements [Message].
func (*Handoff) Type() MessageType { return TypeHandoff }

// Encode implements [Message].
func (m *Handoff) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u32(m.RetryAfterMS)
	if err := enc.name(m.Reason); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodeHandoff decodes a HANDOFF payload.
func DecodeHandoff(payload []byte) (*Handoff, error) {
	dec := newDecBuf(payload)
	m := &Handoff{RetryAfterMS: dec.u32(), Reason: dec.name()}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// HandoffRequest is the first frame on a takeover connection. It is not a HELLO
// and carries no client identity: the peer is already same-UID checked.
type HandoffRequest struct {
	// Version is the handoff protocol schema the takeover understands.
	Version uint16
}

// Type implements [Message].
func (*HandoffRequest) Type() MessageType { return TypeHandoffRequest }

// Encode implements [Message].
func (m *HandoffRequest) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u16(m.Version)
	return enc.bounded()
}

// DecodeHandoffRequest decodes a HANDOFF_REQUEST payload.
func DecodeHandoffRequest(payload []byte) (*HandoffRequest, error) {
	dec := newDecBuf(payload)
	m := &HandoffRequest{Version: dec.u16()}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// HandoffState carries the versioned workspace blob (JSON) for a takeover. The
// listener and worker descriptors travel in the frame's SCM_RIGHTS ancillary
// data, not in the payload.
type HandoffState struct {
	Payload []byte
}

// Type implements [Message].
func (*HandoffState) Type() MessageType { return TypeHandoffState }

// Encode implements [Message].
func (m *HandoffState) Encode() ([]byte, error) {
	enc := &encBuf{}
	if err := enc.bytes(m.Payload); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodeHandoffState decodes a HANDOFF_STATE payload.
func DecodeHandoffState(payload []byte) (*HandoffState, error) {
	dec := newDecBuf(payload)
	m := &HandoffState{Payload: dec.bytes()}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// HandoffAck confirms that the takeover adopted every worker and is serving.
type HandoffAck struct{}

// Type implements [Message].
func (*HandoffAck) Type() MessageType { return TypeHandoffAck }

// Encode implements [Message].
func (*HandoffAck) Encode() ([]byte, error) { return (&encBuf{}).bounded() }

// DecodeHandoffAck decodes an empty HANDOFF_ACK payload.
func DecodeHandoffAck(payload []byte) (*HandoffAck, error) {
	if err := newDecBuf(payload).finish(); err != nil {
		return nil, err
	}
	return &HandoffAck{}, nil
}

// HandoffAbort cancels a handoff; the old core resumes its workers.
type HandoffAbort struct {
	Reason string
}

// Type implements [Message].
func (*HandoffAbort) Type() MessageType { return TypeHandoffAbort }

// Encode implements [Message].
func (m *HandoffAbort) Encode() ([]byte, error) {
	enc := &encBuf{}
	if err := enc.name(m.Reason); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodeHandoffAbort decodes a HANDOFF_ABORT payload.
func DecodeHandoffAbort(payload []byte) (*HandoffAbort, error) {
	dec := newDecBuf(payload)
	m := &HandoffAbort{Reason: dec.name()}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// WorkerSetScrollback changes a live pane's retained scrollback. A session
// config reload sends it to workers whose session has no explicit config
// override.
type WorkerSetScrollback struct {
	PaneID     PaneID
	Scrollback uint32
}

// Type implements [Message].
func (*WorkerSetScrollback) Type() MessageType { return TypeWorkerSetScrollback }

// Encode implements [Message].
func (m *WorkerSetScrollback) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	enc.u32(m.Scrollback)
	return enc.bounded()
}

// DecodeWorkerSetScrollback decodes a WORKER_SET_SCROLLBACK payload.
func DecodeWorkerSetScrollback(payload []byte) (*WorkerSetScrollback, error) {
	dec := newDecBuf(payload)
	m := &WorkerSetScrollback{PaneID: PaneID(dec.u64()), Scrollback: dec.u32()}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}
