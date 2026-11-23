package protocol

import "fmt"

// Minimum encoded sizes that bound a declared list count by the bytes left in
// the payload, so a decoder never sizes a slice from an untrusted count alone.
const (
	// minFeatureBytes is an empty feature name length and its version.
	minFeatureBytes = 4 + 2
	// minSessionSummaryBytes is an id, an empty name length and three counts.
	minSessionSummaryBytes = 8 + 4 + 2 + 2 + 2
)

// Hello is a client's opening handshake message.
type Hello struct {
	// Major is the client's protocol major version.
	Major uint16
	// Minor is the client's protocol minor version.
	Minor uint16
	// Features is the client's feature list. Unknown names are ignored.
	Features []Feature
	// Limits describes what the client can receive.
	Limits Limits
	// ClientID is the client's proposed id. Zero asks the core to assign one.
	ClientID ClientID
	// AttachMode is the desired controller or observer role.
	AttachMode AttachMode
	// Grid is the client's initial grid in cells.
	Grid GridSize
	// CellPx is the client's cell size in device pixels.
	CellPx CellSize
	// QueryBaseline is optional for an observer and expected from a
	// controller. It is used only to answer terminal queries.
	QueryBaseline *QueryBaseline
	// ClientName is a diagnostic client name.
	ClientName string
}

// Type implements [Message].
func (h *Hello) Type() MessageType { return TypeHello }

// Encode implements [Message].
func (h *Hello) Encode() ([]byte, error) {
	if h.AttachMode > AttachObserver {
		return nil, fmt.Errorf("%w: attach mode %d", ErrInvalidPayload, h.AttachMode)
	}
	enc := &encBuf{}
	enc.b = append(enc.b, Magic...)
	enc.u16(h.Major)
	enc.u16(h.Minor)
	if err := enc.features(h.Features); err != nil {
		return nil, err
	}
	enc.limits(h.Limits)
	enc.u64(uint64(h.ClientID))
	enc.u8(uint8(h.AttachMode))
	enc.grid(h.Grid)
	enc.cell(h.CellPx)
	enc.optionalBaseline(h.QueryBaseline)
	if err := enc.name(h.ClientName); err != nil {
		return nil, err
	}
	return enc.b, nil
}

// DecodeHello decodes a HELLO payload. The magic must match [Magic], the attach
// mode must be known and any string field must be valid UTF-8.
func DecodeHello(payload []byte) (*Hello, error) {
	dec := newDecBuf(payload)
	h := &Hello{}

	magic := dec.take(len(Magic))
	if dec.err == nil && string(magic) != Magic {
		dec.fail(fmt.Errorf("%w: HELLO magic", ErrInvalidPayload))
	}

	h.Major = dec.u16()
	h.Minor = dec.u16()
	h.Features = dec.features()
	h.Limits = dec.limits()
	h.ClientID = ClientID(dec.u64())
	h.AttachMode = AttachMode(dec.u8())
	if dec.err == nil && h.AttachMode > AttachObserver {
		dec.fail(fmt.Errorf("%w: attach mode %d", ErrInvalidPayload, h.AttachMode))
	}
	h.Grid = dec.grid()
	h.CellPx = dec.cell()
	h.QueryBaseline = dec.optionalBaseline()
	h.ClientName = dec.name()

	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return h, nil
}

// HelloOK is the core's answer to a HELLO.
type HelloOK struct {
	// Major is the core's protocol major version.
	Major uint16
	// Minor is the core's protocol minor version.
	Minor uint16
	// Features is the core's feature list.
	Features []Feature
	// Limits describes what the core can receive.
	Limits Limits
	// CoreVersion is a diagnostic core version string.
	CoreVersion string
	// ClientID is the id assigned to this client.
	ClientID ClientID
	// Sessions lists the sessions available to attach to.
	Sessions []SessionSummary
}

// Type implements [Message].
func (h *HelloOK) Type() MessageType { return TypeHelloOK }

// Encode implements [Message].
func (h *HelloOK) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u16(h.Major)
	enc.u16(h.Minor)
	if err := enc.features(h.Features); err != nil {
		return nil, err
	}
	enc.limits(h.Limits)
	if err := enc.name(h.CoreVersion); err != nil {
		return nil, err
	}
	enc.u64(uint64(h.ClientID))
	if err := enc.sessions(h.Sessions); err != nil {
		return nil, err
	}
	return enc.b, nil
}

// DecodeHelloOK decodes a HELLO_OK payload.
func DecodeHelloOK(payload []byte) (*HelloOK, error) {
	dec := newDecBuf(payload)
	h := &HelloOK{}
	h.Major = dec.u16()
	h.Minor = dec.u16()
	h.Features = dec.features()
	h.Limits = dec.limits()
	h.CoreVersion = dec.name()
	h.ClientID = ClientID(dec.u64())
	h.Sessions = dec.sessions()
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return h, nil
}

// limits appends a Limits block.
func (e *encBuf) limits(l Limits) {
	e.u32(l.MaxFrame)
	e.u16(l.MaxRowsPerFrame)
	e.u32(l.MaxSnapshotBytes)
	e.u32(l.MaxImageBytes)
	e.u32(l.ImageFormats)
}

// limits reads a Limits block.
func (d *decBuf) limits() Limits {
	return Limits{
		MaxFrame:         d.u32(),
		MaxRowsPerFrame:  d.u16(),
		MaxSnapshotBytes: d.u32(),
		MaxImageBytes:    d.u32(),
		ImageFormats:     d.u32(),
	}
}

// grid appends a grid size.
func (e *encBuf) grid(g GridSize) {
	e.u16(g.Cols)
	e.u16(g.Rows)
}

// grid reads a grid size and rejects values beyond the terminal caps, so an
// over-large client size cannot reach a worker. Zero still means "use the
// server default".
func (d *decBuf) grid() GridSize {
	g := GridSize{Cols: d.u16(), Rows: d.u16()}
	if g.Cols > MaxGridCols {
		d.fail(fmt.Errorf("%w: grid cols %d exceeds %d", ErrInvalidPayload, g.Cols, MaxGridCols))
	}
	if g.Rows > MaxGridRows {
		d.fail(fmt.Errorf("%w: grid rows %d exceeds %d", ErrInvalidPayload, g.Rows, MaxGridRows))
	}
	return g
}

// cell appends a cell size.
func (e *encBuf) cell(c CellSize) {
	e.u16(c.W)
	e.u16(c.H)
}

// cell reads a cell size.
func (d *decBuf) cell() CellSize {
	return CellSize{W: d.u16(), H: d.u16()}
}

// features appends a bounded feature list.
func (e *encBuf) features(features []Feature) error {
	if len(features) > MaxFeatures {
		return fmt.Errorf("%w: feature count %d exceeds %d", ErrInvalidPayload, len(features), MaxFeatures)
	}
	e.u16(uint16(len(features)))
	for _, feature := range features {
		if err := e.featureName(feature.Name); err != nil {
			return err
		}
		e.u16(feature.Version)
	}
	return nil
}

// features reads a bounded feature list.
func (d *decBuf) features() []Feature {
	n := int(d.u16())
	if d.err != nil {
		return nil
	}
	if n > MaxFeatures {
		d.fail(fmt.Errorf("%w: feature count %d exceeds %d", ErrInvalidPayload, n, MaxFeatures))
		return nil
	}
	if n == 0 {
		return nil
	}
	if n > (len(d.b)-d.off)/minFeatureBytes {
		d.fail(fmt.Errorf("%w: feature count %d exceeds remaining bytes", ErrInvalidPayload, n))
		return nil
	}
	features := make([]Feature, 0, n)
	for i := 0; i < n; i++ {
		name := d.featureName()
		version := d.u16()
		if d.err != nil {
			return nil
		}
		features = append(features, Feature{Name: name, Version: version})
	}
	return features
}

// queryBaseline appends the fixed query baseline fields.
func (e *encBuf) queryBaseline(q *QueryBaseline) {
	e.rgb(q.Foreground)
	e.rgb(q.Background)
	e.rgb(q.Cursor)
	for _, color := range q.Palette {
		e.rgb(color)
	}
	e.u8(q.CursorStyle)
	e.boolean(q.CursorBlink)
}

// queryBaseline reads the fixed query baseline fields.
func (d *decBuf) queryBaseline() *QueryBaseline {
	q := &QueryBaseline{}
	q.Foreground = d.rgb()
	q.Background = d.rgb()
	q.Cursor = d.rgb()
	for i := range q.Palette {
		q.Palette[i] = d.rgb()
	}
	q.CursorStyle = d.u8()
	q.CursorBlink = d.boolean()
	if d.err != nil {
		return nil
	}
	if q.CursorStyle > 6 {
		d.fail(fmt.Errorf("%w: cursor style %d", ErrInvalidPayload, q.CursorStyle))
		return nil
	}
	return q
}

// optionalBaseline appends a presence byte and, when set, the baseline.
func (e *encBuf) optionalBaseline(q *QueryBaseline) {
	if q == nil {
		e.u8(0)
		return
	}
	e.u8(1)
	e.queryBaseline(q)
}

// optionalBaseline reads a presence byte and, when set, the baseline.
func (d *decBuf) optionalBaseline() *QueryBaseline {
	present := d.boolean()
	if d.err != nil || !present {
		return nil
	}
	return d.queryBaseline()
}

// sessions appends a bounded session summary list.
func (e *encBuf) sessions(sessions []SessionSummary) error {
	if len(sessions) > MaxSessions {
		return fmt.Errorf("%w: session count %d exceeds %d", ErrInvalidPayload, len(sessions), MaxSessions)
	}
	e.u16(uint16(len(sessions)))
	for _, session := range sessions {
		if err := e.sessionSummary(&session); err != nil {
			return err
		}
	}
	return nil
}

// sessionSummary appends one summary entry.
func (e *encBuf) sessionSummary(session *SessionSummary) error {
	e.u64(uint64(session.ID))
	if err := e.name(session.Name); err != nil {
		return err
	}
	e.u16(session.Tabs)
	e.u16(session.Panes)
	e.u16(session.Controllers)
	return nil
}

// sessionSummary reads one summary entry.
func (d *decBuf) sessionSummary() SessionSummary {
	return SessionSummary{
		ID:          SessionID(d.u64()),
		Name:        d.name(),
		Tabs:        d.u16(),
		Panes:       d.u16(),
		Controllers: d.u16(),
	}
}

// sessions reads a bounded session summary list.
func (d *decBuf) sessions() []SessionSummary {
	n := int(d.u16())
	if d.err != nil {
		return nil
	}
	if n > MaxSessions {
		d.fail(fmt.Errorf("%w: session count %d exceeds %d", ErrInvalidPayload, n, MaxSessions))
		return nil
	}
	if n == 0 {
		return nil
	}
	if n > (len(d.b)-d.off)/minSessionSummaryBytes {
		d.fail(fmt.Errorf("%w: session count %d exceeds remaining bytes", ErrInvalidPayload, n))
		return nil
	}
	sessions := make([]SessionSummary, 0, n)
	for i := 0; i < n; i++ {
		session := d.sessionSummary()
		if d.err != nil {
			return nil
		}
		sessions = append(sessions, session)
	}
	return sessions
}
