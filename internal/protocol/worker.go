package protocol

import "fmt"

// WorkerSessionConfig is the process configuration a core passes to a pane
// worker. Workers never read a config file; everything they need arrives here.
type WorkerSessionConfig struct {
	// Name is the executable name or path.
	Name string
	// Args is the argument list, excluding argv[0].
	Args []string
	// Env is the complete child environment in "KEY=VALUE" form.
	Env []string
	// Dir is the initial working directory; empty keeps the worker's cwd.
	Dir string
	// Scrollback is the retained scrollback line count.
	Scrollback uint32
}

// WorkerInit opens a worker: protocol version, features and limits, the pane
// identifier, the session config and the initial grid and cell sizes.
type WorkerInit struct {
	// Major and Minor are the core's protocol version.
	Major, Minor uint16
	// Features is the core's feature list.
	Features []Feature
	// Limits describes what the core can receive from the worker.
	Limits Limits
	// PaneID is the core's stable pane identifier.
	PaneID PaneID
	// Config is the session/process configuration.
	Config WorkerSessionConfig
	// Grid is the initial grid in cells.
	Grid GridSize
	// CellPx is the initial cell size in device pixels.
	CellPx CellSize
	// LogLevel is the worker's diagnostic verbosity (0 is the default).
	LogLevel uint8
}

// Type implements [Message].
func (*WorkerInit) Type() MessageType { return TypeWorkerInit }

// Encode implements [Message].
func (m *WorkerInit) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u16(m.Major)
	enc.u16(m.Minor)
	if err := enc.features(m.Features); err != nil {
		return nil, err
	}
	enc.limits(m.Limits)
	enc.u64(uint64(m.PaneID))
	if err := enc.workerSessionConfig(&m.Config); err != nil {
		return nil, err
	}
	if m.Grid.Cols < 1 || m.Grid.Cols > MaxGridCols {
		return nil, fmt.Errorf("%w: grid cols %d", ErrInvalidPayload, m.Grid.Cols)
	}
	if m.Grid.Rows < 1 || m.Grid.Rows > MaxGridRows {
		return nil, fmt.Errorf("%w: grid rows %d", ErrInvalidPayload, m.Grid.Rows)
	}
	enc.grid(m.Grid)
	enc.cell(m.CellPx)
	enc.u8(m.LogLevel)
	return enc.bounded()
}

// DecodeWorkerInit decodes a WORKER_INIT payload.
func DecodeWorkerInit(payload []byte) (*WorkerInit, error) {
	dec := newDecBuf(payload)
	m := &WorkerInit{}
	m.Major = dec.u16()
	m.Minor = dec.u16()
	m.Features = dec.features()
	m.Limits = dec.limits()
	m.PaneID = PaneID(dec.u64())
	m.Config = dec.workerSessionConfig()
	m.Grid = dec.grid()
	m.CellPx = dec.cell()
	m.LogLevel = dec.u8()
	if dec.err != nil {
		return nil, dec.err
	}
	if m.Grid.Cols < 1 || m.Grid.Cols > MaxGridCols {
		dec.fail(fmt.Errorf("%w: grid cols %d", ErrInvalidPayload, m.Grid.Cols))
	}
	if m.Grid.Rows < 1 || m.Grid.Rows > MaxGridRows {
		dec.fail(fmt.Errorf("%w: grid rows %d", ErrInvalidPayload, m.Grid.Rows))
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// workerSessionConfig appends a bounded session config block.
func (e *encBuf) workerSessionConfig(c *WorkerSessionConfig) error {
	if err := e.strLimit(c.Name, MaxPathLen); err != nil {
		return err
	}
	if len(c.Args) > MaxArgs {
		return fmt.Errorf("%w: argument count %d exceeds %d", ErrInvalidPayload, len(c.Args), MaxArgs)
	}
	e.u16(uint16(len(c.Args)))
	for _, arg := range c.Args {
		if err := e.strLimit(arg, MaxArgLen); err != nil {
			return err
		}
	}
	if len(c.Env) > MaxEnv {
		return fmt.Errorf("%w: environment count %d exceeds %d", ErrInvalidPayload, len(c.Env), MaxEnv)
	}
	e.u16(uint16(len(c.Env)))
	for _, entry := range c.Env {
		if err := e.strLimit(entry, MaxEnvLen); err != nil {
			return err
		}
	}
	if err := e.strLimit(c.Dir, MaxPathLen); err != nil {
		return err
	}
	if c.Scrollback > MaxScrollback {
		return fmt.Errorf("%w: scrollback %d exceeds %d", ErrInvalidPayload, c.Scrollback, MaxScrollback)
	}
	e.u32(c.Scrollback)
	return nil
}

// workerSessionConfig reads a bounded session config block.
func (d *decBuf) workerSessionConfig() WorkerSessionConfig {
	var c WorkerSessionConfig
	c.Name = d.str(MaxPathLen)
	args := int(d.u16())
	if d.err != nil {
		return WorkerSessionConfig{}
	}
	if args > MaxArgs {
		d.fail(fmt.Errorf("%w: argument count %d exceeds %d", ErrInvalidPayload, args, MaxArgs))
		return WorkerSessionConfig{}
	}
	if args > (len(d.b)-d.off)/4 {
		d.fail(fmt.Errorf("%w: argument count %d exceeds remaining bytes", ErrInvalidPayload, args))
		return WorkerSessionConfig{}
	}
	if args > 0 {
		c.Args = make([]string, 0, args)
		for i := 0; i < args; i++ {
			c.Args = append(c.Args, d.str(MaxArgLen))
		}
	}
	env := int(d.u16())
	if d.err != nil {
		return WorkerSessionConfig{}
	}
	if env > MaxEnv {
		d.fail(fmt.Errorf("%w: environment count %d exceeds %d", ErrInvalidPayload, env, MaxEnv))
		return WorkerSessionConfig{}
	}
	if env > (len(d.b)-d.off)/4 {
		d.fail(fmt.Errorf("%w: environment count %d exceeds remaining bytes", ErrInvalidPayload, env))
		return WorkerSessionConfig{}
	}
	if env > 0 {
		c.Env = make([]string, 0, env)
		for i := 0; i < env; i++ {
			c.Env = append(c.Env, d.str(MaxEnvLen))
		}
	}
	c.Dir = d.str(MaxPathLen)
	c.Scrollback = d.u32()
	if d.err != nil {
		return WorkerSessionConfig{}
	}
	if c.Scrollback > MaxScrollback {
		d.fail(fmt.Errorf("%w: scrollback %d exceeds %d", ErrInvalidPayload, c.Scrollback, MaxScrollback))
		return WorkerSessionConfig{}
	}
	return c
}

// WorkerReady reports that the worker's PTY and child started.
type WorkerReady struct {
	// PaneID is the pane identifier from WORKER_INIT.
	PaneID PaneID
	// PID is the child process id.
	PID int32
	// Major and Minor are the worker's protocol version.
	Major, Minor uint16
	// Features is the worker's feature list.
	Features []Feature
}

// Type implements [Message].
func (*WorkerReady) Type() MessageType { return TypeWorkerReady }

// Encode implements [Message].
func (m *WorkerReady) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	enc.i32(m.PID)
	enc.u16(m.Major)
	enc.u16(m.Minor)
	if err := enc.features(m.Features); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodeWorkerReady decodes a WORKER_READY payload.
func DecodeWorkerReady(payload []byte) (*WorkerReady, error) {
	dec := newDecBuf(payload)
	m := &WorkerReady{
		PaneID: PaneID(dec.u64()),
		PID:    dec.i32(),
		Major:  dec.u16(),
		Minor:  dec.u16(),
	}
	m.Features = dec.features()
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// WorkerInput writes already-encoded input bytes to the worker's PTY.
type WorkerInput struct {
	// PaneID is the target pane.
	PaneID PaneID
	// Data is the encoded key, mouse or paste bytes.
	Data []byte
}

// Type implements [Message].
func (*WorkerInput) Type() MessageType { return TypeWorkerInput }

// Encode implements [Message].
func (m *WorkerInput) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	if err := enc.bytes(m.Data); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodeWorkerInput decodes a WORKER_INPUT payload.
func DecodeWorkerInput(payload []byte) (*WorkerInput, error) {
	dec := newDecBuf(payload)
	m := &WorkerInput{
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

// WorkerResize changes the worker's grid and cell pixel size.
type WorkerResize struct {
	// PaneID is the pane to resize.
	PaneID PaneID
	// Cols and Rows are the new grid dimensions.
	Cols, Rows uint16
	// CellPx is the new cell size in device pixels.
	CellPx CellSize
}

// Type implements [Message].
func (*WorkerResize) Type() MessageType { return TypeWorkerResize }

// Encode implements [Message].
func (m *WorkerResize) Encode() ([]byte, error) {
	if m.Cols < 1 || m.Cols > MaxGridCols {
		return nil, fmt.Errorf("%w: grid cols %d", ErrInvalidPayload, m.Cols)
	}
	if m.Rows < 1 || m.Rows > MaxGridRows {
		return nil, fmt.Errorf("%w: grid rows %d", ErrInvalidPayload, m.Rows)
	}
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	enc.u16(m.Cols)
	enc.u16(m.Rows)
	enc.cell(m.CellPx)
	return enc.bounded()
}

// DecodeWorkerResize decodes a WORKER_RESIZE payload.
func DecodeWorkerResize(payload []byte) (*WorkerResize, error) {
	dec := newDecBuf(payload)
	m := &WorkerResize{
		PaneID: PaneID(dec.u64()),
		Cols:   dec.u16(),
		Rows:   dec.u16(),
		CellPx: dec.cell(),
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if m.Cols < 1 || m.Cols > MaxGridCols {
		dec.fail(fmt.Errorf("%w: grid cols %d", ErrInvalidPayload, m.Cols))
	}
	if m.Rows < 1 || m.Rows > MaxGridRows {
		dec.fail(fmt.Errorf("%w: grid rows %d", ErrInvalidPayload, m.Rows))
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// WorkerSnapshotRequest asks for a full snapshot. The generation is echoed in
// the WORKER_FULL reply so a stale snapshot can be discarded.
type WorkerSnapshotRequest struct {
	// PaneID is the pane to snapshot.
	PaneID PaneID
	// Generation is the requested snapshot generation.
	Generation uint64
}

// Type implements [Message].
func (*WorkerSnapshotRequest) Type() MessageType { return TypeWorkerSnapshotRequest }

// Encode implements [Message].
func (m *WorkerSnapshotRequest) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	enc.u64(m.Generation)
	return enc.bounded()
}

// DecodeWorkerSnapshotRequest decodes a WORKER_SNAPSHOT_REQUEST payload.
func DecodeWorkerSnapshotRequest(payload []byte) (*WorkerSnapshotRequest, error) {
	dec := newDecBuf(payload)
	m := &WorkerSnapshotRequest{
		PaneID:     PaneID(dec.u64()),
		Generation: dec.u64(),
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// WorkerHistoryRequest asks for a page of scrollback rows. The request id is
// echoed in the WORKER_ROWS reply.
type WorkerHistoryRequest struct {
	// PaneID is the pane to read.
	PaneID PaneID
	// RequestID correlates the WORKER_ROWS reply.
	RequestID RequestID
	// First is the first absolute document row.
	First uint64
	// Count is the maximum number of rows to return.
	Count uint32
}

// Type implements [Message].
func (*WorkerHistoryRequest) Type() MessageType { return TypeWorkerHistoryRequest }

// Encode implements [Message].
func (m *WorkerHistoryRequest) Encode() ([]byte, error) {
	if m.Count < 1 || m.Count > MaxRowsPerMessage {
		return nil, fmt.Errorf("%w: history count %d", ErrInvalidPayload, m.Count)
	}
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	enc.u64(uint64(m.RequestID))
	enc.u64(m.First)
	enc.u32(m.Count)
	return enc.bounded()
}

// DecodeWorkerHistoryRequest decodes a WORKER_HISTORY_REQUEST payload.
func DecodeWorkerHistoryRequest(payload []byte) (*WorkerHistoryRequest, error) {
	dec := newDecBuf(payload)
	m := &WorkerHistoryRequest{
		PaneID:    PaneID(dec.u64()),
		RequestID: RequestID(dec.u64()),
		First:     dec.u64(),
		Count:     dec.u32(),
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if m.Count < 1 || m.Count > MaxRowsPerMessage {
		dec.fail(fmt.Errorf("%w: history count %d", ErrInvalidPayload, m.Count))
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// WorkerPolicyReply answers a worker event that requested a policy decision,
// currently a clipboard write.
type WorkerPolicyReply struct {
	// RequestID matches the event's request id.
	RequestID RequestID
	// Allowed is the decision.
	Allowed bool
	// Data is optional decision-specific data.
	Data []byte
}

// Type implements [Message].
func (*WorkerPolicyReply) Type() MessageType { return TypeWorkerPolicyReply }

// Encode implements [Message].
func (m *WorkerPolicyReply) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.RequestID))
	enc.boolean(m.Allowed)
	if err := enc.bytes(m.Data); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodeWorkerPolicyReply decodes a WORKER_POLICY_REPLY payload.
func DecodeWorkerPolicyReply(payload []byte) (*WorkerPolicyReply, error) {
	dec := newDecBuf(payload)
	m := &WorkerPolicyReply{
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

// WorkerSetInterest turns the damage stream for a pane on or off. A detached
// pane keeps parsing but sends no damage frames.
type WorkerSetInterest struct {
	// PaneID is the pane.
	PaneID PaneID
	// WantDamage requests damage frames when true.
	WantDamage bool
}

// Type implements [Message].
func (*WorkerSetInterest) Type() MessageType { return TypeWorkerSetInterest }

// Encode implements [Message].
func (m *WorkerSetInterest) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	enc.boolean(m.WantDamage)
	return enc.bounded()
}

// DecodeWorkerSetInterest decodes a WORKER_SET_INTEREST payload.
func DecodeWorkerSetInterest(payload []byte) (*WorkerSetInterest, error) {
	dec := newDecBuf(payload)
	m := &WorkerSetInterest{
		PaneID:     PaneID(dec.u64()),
		WantDamage: dec.boolean(),
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// WorkerShutdown asks a worker to close its PTY and exit. It carries no fields.
type WorkerShutdown struct{}

// Type implements [Message].
func (*WorkerShutdown) Type() MessageType { return TypeWorkerShutdown }

// Encode implements [Message].
func (*WorkerShutdown) Encode() ([]byte, error) { return (&encBuf{}).bounded() }

// DecodeWorkerShutdown decodes an empty WORKER_SHUTDOWN payload.
func DecodeWorkerShutdown(payload []byte) (*WorkerShutdown, error) {
	if err := newDecBuf(payload).finish(); err != nil {
		return nil, err
	}
	return &WorkerShutdown{}, nil
}

// WorkerFull is a complete pane snapshot.
type WorkerFull struct {
	// PaneID is the pane the snapshot describes.
	PaneID PaneID
	// Snapshot is the full state, tables and every visible row.
	Snapshot PaneSnapshot
}

// Type implements [Message].
func (*WorkerFull) Type() MessageType { return TypeWorkerFull }

// Encode implements [Message].
func (m *WorkerFull) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	if err := enc.paneSnapshot(&m.Snapshot); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodeWorkerFull decodes a WORKER_FULL payload.
func DecodeWorkerFull(payload []byte) (*WorkerFull, error) {
	dec := newDecBuf(payload)
	m := &WorkerFull{PaneID: PaneID(dec.u64())}
	m.Snapshot = dec.paneSnapshot()
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// WorkerDamage carries damaged visible rows and current pane state.
type WorkerDamage struct {
	// PaneID is the pane the damage describes.
	PaneID PaneID
	// Damage is the state and changed rows.
	Damage PaneDamage
}

// Type implements [Message].
func (*WorkerDamage) Type() MessageType { return TypeWorkerDamage }

// Encode implements [Message].
func (m *WorkerDamage) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	if err := enc.paneDamage(&m.Damage); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodeWorkerDamage decodes a WORKER_DAMAGE payload.
func DecodeWorkerDamage(payload []byte) (*WorkerDamage, error) {
	dec := newDecBuf(payload)
	m := &WorkerDamage{PaneID: PaneID(dec.u64())}
	m.Damage = dec.paneDamage()
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// WorkerRows carries a page of scrollback rows or additional row data.
type WorkerRows struct {
	// PaneID is the pane the rows belong to.
	PaneID PaneID
	// RequestID matches the WORKER_HISTORY_REQUEST, or is zero for unsolicited
	// rows.
	RequestID RequestID
	// History is the page.
	History PaneHistory
}

// Type implements [Message].
func (*WorkerRows) Type() MessageType { return TypeWorkerRows }

// Encode implements [Message].
func (m *WorkerRows) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	enc.u64(uint64(m.RequestID))
	if err := enc.paneHistory(&m.History); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodeWorkerRows decodes a WORKER_ROWS payload.
func DecodeWorkerRows(payload []byte) (*WorkerRows, error) {
	dec := newDecBuf(payload)
	m := &WorkerRows{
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

// WorkerState carries pane state with no row data.
type WorkerState struct {
	// PaneID is the pane the state describes.
	PaneID PaneID
	// Generation is the snapshot generation the state applies to.
	Generation uint64
	// State is the current pane state.
	State PaneState
}

// Type implements [Message].
func (*WorkerState) Type() MessageType { return TypeWorkerState }

// Encode implements [Message].
func (m *WorkerState) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	enc.u64(m.Generation)
	if err := enc.paneState(&m.State); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodeWorkerState decodes a WORKER_STATE payload.
func DecodeWorkerState(payload []byte) (*WorkerState, error) {
	dec := newDecBuf(payload)
	m := &WorkerState{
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

// WorkerEvent carries one terminal side effect from a worker.
type WorkerEvent struct {
	// PaneID is the pane that produced the event.
	PaneID PaneID
	// Event is the presentation-neutral event envelope.
	Event PaneEvent
}

// Type implements [Message].
func (*WorkerEvent) Type() MessageType { return TypeWorkerEvent }

// Encode implements [Message].
func (m *WorkerEvent) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	if err := enc.paneEvent(&m.Event); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodeWorkerEvent decodes a WORKER_EVENT payload.
func DecodeWorkerEvent(payload []byte) (*WorkerEvent, error) {
	dec := newDecBuf(payload)
	m := &WorkerEvent{PaneID: PaneID(dec.u64())}
	m.Event = dec.paneEvent()
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// WorkerExit reports the child's exit status and signal.
type WorkerExit struct {
	// PaneID is the pane whose child exited.
	PaneID PaneID
	// Status is the exit code.
	Status int32
	// Signal is the terminating signal, or zero.
	Signal int32
}

// Type implements [Message].
func (*WorkerExit) Type() MessageType { return TypeWorkerExit }

// Encode implements [Message].
func (m *WorkerExit) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	enc.i32(m.Status)
	enc.i32(m.Signal)
	return enc.bounded()
}

// DecodeWorkerExit decodes a WORKER_EXIT payload.
func DecodeWorkerExit(payload []byte) (*WorkerExit, error) {
	dec := newDecBuf(payload)
	m := &WorkerExit{
		PaneID: PaneID(dec.u64()),
		Status: dec.i32(),
		Signal: dec.i32(),
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// WorkerError reports a recoverable worker failure.
type WorkerError struct {
	// Code is the machine-readable failure class.
	Code ErrorCode
	// Message is a human-readable description.
	Message string
	// RequestID correlates the error with a request. Zero means no request.
	RequestID RequestID
	// Retryable reports whether the operation may be retried.
	Retryable bool
}

// Type implements [Message].
func (*WorkerError) Type() MessageType { return TypeWorkerError }

// Encode implements [Message].
func (m *WorkerError) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u16(uint16(m.Code))
	if err := enc.str(m.Message); err != nil {
		return nil, err
	}
	enc.u64(uint64(m.RequestID))
	enc.boolean(m.Retryable)
	return enc.bounded()
}

// DecodeWorkerError decodes a WORKER_ERROR payload.
func DecodeWorkerError(payload []byte) (*WorkerError, error) {
	dec := newDecBuf(payload)
	m := &WorkerError{
		Code:      ErrorCode(dec.u16()),
		Message:   dec.str(MaxStringLen),
		RequestID: RequestID(dec.u64()),
		Retryable: dec.boolean(),
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// WorkerFatal reports a worker startup failure. The worker exits after it.
type WorkerFatal struct {
	// Code is the machine-readable failure class.
	Code ErrorCode
	// Message is a human-readable description.
	Message string
}

// Type implements [Message].
func (*WorkerFatal) Type() MessageType { return TypeWorkerFatal }

// Encode implements [Message].
func (m *WorkerFatal) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u16(uint16(m.Code))
	if err := enc.str(m.Message); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodeWorkerFatal decodes a WORKER_FATAL payload.
func DecodeWorkerFatal(payload []byte) (*WorkerFatal, error) {
	dec := newDecBuf(payload)
	m := &WorkerFatal{
		Code:    ErrorCode(dec.u16()),
		Message: dec.str(MaxStringLen),
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// WorkerQueryBaseline carries the controller's query baseline to one pane
// worker. It is sent after WORKER_INIT and again when the controller changes
// its theme; it never affects rendering, only query replies.
type WorkerQueryBaseline struct {
	// PaneID is the pane whose worker should apply the baseline.
	PaneID PaneID
	// Baseline is the controller's base colours, palette and cursor defaults.
	Baseline QueryBaseline
}

// Type implements [Message].
func (*WorkerQueryBaseline) Type() MessageType { return TypeWorkerQueryBaseline }

// Encode implements [Message].
func (m *WorkerQueryBaseline) Encode() ([]byte, error) {
	if m.Baseline.CursorStyle > 6 {
		return nil, fmt.Errorf("%w: cursor style %d", ErrInvalidPayload, m.Baseline.CursorStyle)
	}
	enc := &encBuf{}
	enc.u64(uint64(m.PaneID))
	enc.queryBaseline(&m.Baseline)
	return enc.bounded()
}

// DecodeWorkerQueryBaseline decodes a WORKER_QUERY_BASELINE payload.
func DecodeWorkerQueryBaseline(payload []byte) (*WorkerQueryBaseline, error) {
	dec := newDecBuf(payload)
	m := &WorkerQueryBaseline{PaneID: PaneID(dec.u64())}
	baseline := dec.queryBaseline()
	if dec.err != nil {
		return nil, dec.err
	}
	m.Baseline = *baseline
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}
