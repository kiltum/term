package protocol

import (
	"fmt"
	"unicode/utf8"
)

// Bounds applied to decoded payloads. Every bound is independent of the frame
// limit so a small payload cannot request a large allocation through a count or
// length field.
const (
	// MaxStringLen is the largest string or byte field payload.
	MaxStringLen = 1 << 20
	// MaxNameLen is the largest client, session or core name.
	MaxNameLen = 4096
	// MaxFeatureNameLen is the largest feature name.
	MaxFeatureNameLen = 128
	// MaxFeatures is the largest feature list a handshake may carry.
	MaxFeatures = 256
	// MaxSessions is the largest session summary list a message may carry.
	MaxSessions = 1024
	// MaxPaneIDs is the largest pane id list an ATTACHED message may carry.
	MaxPaneIDs = 4096
	// MaxTopologyNodes is the largest number of nodes in one topology tree.
	MaxTopologyNodes = 4096
	// MaxTopologyDepth is the largest nesting depth of a topology tree.
	MaxTopologyDepth = 64
	// MaxTabs is the largest tab list an ATTACHED or TOPOLOGY message may
	// carry.
	MaxTabs = 256
)

// Bounds applied to pane snapshots, worker messages and terminal events. They
// mirror the terminal's own grid and image limits in docs/SECURITY.md and keep
// a decoded count from requesting an allocation larger than the payload that
// declared it.
const (
	// MaxGridCols is the largest terminal grid width, matching the core's
	// window-operation clamp.
	MaxGridCols = 1000
	// MaxGridRows is the largest terminal grid height.
	MaxGridRows = 500
	// MaxRowsPerMessage is the largest row list in one damage or history frame.
	MaxRowsPerMessage = 1024
	// MaxColumnsPerRow is the largest cell list in one row.
	MaxColumnsPerRow = MaxGridCols
	// MaxClusters is the largest cluster table a frame may carry.
	MaxClusters = 8192
	// MaxClusterStringLen is the largest one grapheme cluster, matching vt's
	// per-cell cluster cap.
	MaxClusterStringLen = 1024
	// MaxClusterTableBytes bounds the total cluster strings in one frame.
	MaxClusterTableBytes = 1 << 20
	// MaxLinks is the largest hyperlink table a frame may carry.
	MaxLinks = 1024
	// MaxLinkURILen is the largest stored OSC 8 URI.
	MaxLinkURILen = 2048
	// MaxLinkParamsLen is the largest stored OSC 8 params component.
	MaxLinkParamsLen = 2048
	// MaxLinkTableBytes bounds the total URI and params bytes in one frame.
	MaxLinkTableBytes = 1 << 20
	// MaxTitleLen is the largest title or icon title.
	MaxTitleLen = 4096
	// MaxPathLen is the largest working directory, shell name or argument.
	MaxPathLen = 8192
	// MaxArgs is the largest argument list in a worker session config.
	MaxArgs = 4096
	// MaxArgLen is the largest one shell argument.
	MaxArgLen = 64 << 10
	// MaxEnv is the largest environment list in a worker session config.
	MaxEnv = 8192
	// MaxEnvLen is the largest one environment entry.
	MaxEnvLen = 64 << 10
	// MaxScrollback is the largest accepted scrollback line count.
	MaxScrollback = 1 << 20
	// MaxEventTextLen bounds the text of a title, cwd, pointer or agent event.
	MaxEventTextLen = 8192
	// MaxNotificationBodyLen bounds a desktop notification body.
	MaxNotificationBodyLen = 8192
	// MaxClipboardDataLen bounds one OSC 52 payload carried in an event.
	MaxClipboardDataLen = 1 << 20
)

// minCellBytes is the smallest encoded cell: a default-mode color costs one
// byte each, and every fixed field is always present. Decoders use it to bound
// a declared cell count by the bytes that remain in the payload.
const minCellBytes = 31

// minRowBytes is the smallest encoded row: an index, a wrapped flag and a cell
// count.
const minRowBytes = 5

// minTabBytes is the smallest encoded tab: a tab id, a leaf topology node (kind,
// node id and pane id) and the active pane id.
const minTabBytes = 8 + 1 + 8 + 8 + 8

// encBuf builds a payload. Methods never fail except where a value cannot be
// represented on the wire.
type encBuf struct {
	b []byte
}

// u8 appends one byte.
func (e *encBuf) u8(v uint8) { e.b = append(e.b, v) }

// boolean appends a one-byte boolean.
func (e *encBuf) boolean(v bool) {
	if v {
		e.u8(1)
		return
	}
	e.u8(0)
}

// u16 appends a little-endian uint16.
func (e *encBuf) u16(v uint16) { e.b = append(e.b, byte(v), byte(v>>8)) }

// u32 appends a little-endian uint32.
func (e *encBuf) u32(v uint32) {
	e.b = append(e.b, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
}

// u64 appends a little-endian uint64.
func (e *encBuf) u64(v uint64) {
	for shift := 0; shift < 64; shift += 8 {
		e.b = append(e.b, byte(v>>shift))
	}
}

// i32 appends a little-endian two's-complement int32.
func (e *encBuf) i32(v int32) { e.u32(uint32(v)) }

// rgb appends three color bytes.
func (e *encBuf) rgb(c RGB) {
	e.u8(c.R)
	e.u8(c.G)
	e.u8(c.B)
}

// str appends a u32 length followed by UTF-8 bytes. It rejects strings that
// exceed MaxStringLen or are not valid UTF-8.
func (e *encBuf) str(s string) error { return e.strLimit(s, MaxStringLen) }

// strLimit appends a u32 length followed by UTF-8 bytes, rejecting a string
// longer than limit or not valid UTF-8.
func (e *encBuf) strLimit(s string, limit int) error {
	if len(s) > limit {
		return fmt.Errorf("%w: string length %d exceeds %d", ErrInvalidPayload, len(s), limit)
	}
	if !utf8.ValidString(s) {
		return fmt.Errorf("%w: string field", ErrInvalidUTF8)
	}
	e.u32(uint32(len(s)))
	e.b = append(e.b, s...)
	return nil
}

// name appends a bounded name string.
func (e *encBuf) name(s string) error {
	if len(s) > MaxNameLen {
		return fmt.Errorf("%w: name length %d exceeds %d", ErrInvalidPayload, len(s), MaxNameLen)
	}
	return e.str(s)
}

// featureName appends a bounded, non-empty feature name.
func (e *encBuf) featureName(s string) error {
	if s == "" {
		return fmt.Errorf("%w: empty feature name", ErrInvalidPayload)
	}
	if len(s) > MaxFeatureNameLen {
		return fmt.Errorf("%w: feature name length %d exceeds %d", ErrInvalidPayload, len(s), MaxFeatureNameLen)
	}
	return e.str(s)
}

// bytes appends a u32 length followed by raw bytes.
func (e *encBuf) bytes(p []byte) error {
	if uint64(len(p)) > uint64(^uint32(0)) {
		return fmt.Errorf("%w: byte length %d", ErrInvalidPayload, len(p))
	}
	e.u32(uint32(len(p)))
	e.b = append(e.b, p...)
	return nil
}

// bounded returns the payload if a frame carrying it would fit in MaxFrame.
// Snapshot and row messages use it so an over-large state is rejected with a
// clear error instead of being silently truncated or written as an invalid
// frame.
func (e *encBuf) bounded() ([]byte, error) {
	frameLen := uint64(len(e.b)) + MinFrameLen
	if frameLen > uint64(MaxFrame) {
		return nil, fmt.Errorf("%w: payload %d exceeds max frame %d", ErrFrameTooLarge, frameLen, MaxFrame)
	}
	return e.b, nil
}

// decBuf decodes a payload. The first failure is sticky and every later read
// returns a zero value, so callers can decode a fixed layout and check err once.
type decBuf struct {
	b   []byte
	off int
	err error
}

// newDecBuf wraps a payload for decoding.
func newDecBuf(b []byte) *decBuf { return &decBuf{b: b} }

// fail records the first decoding failure.
func (d *decBuf) fail(err error) {
	if d.err == nil {
		d.err = err
	}
}

// take returns the next n bytes or records a truncation error.
func (d *decBuf) take(n int) []byte {
	if d.err != nil {
		return nil
	}
	if n < 0 || n > len(d.b)-d.off {
		d.fail(fmt.Errorf("%w: need %d bytes, have %d", ErrInvalidPayload, n, len(d.b)-d.off))
		return nil
	}
	b := d.b[d.off : d.off+n]
	d.off += n
	return b
}

// u8 reads one byte.
func (d *decBuf) u8() uint8 {
	b := d.take(1)
	if b == nil {
		return 0
	}
	return b[0]
}

// boolean reads a one-byte boolean and rejects values other than 0 and 1.
func (d *decBuf) boolean() bool {
	v := d.u8()
	if d.err != nil {
		return false
	}
	if v > 1 {
		d.fail(fmt.Errorf("%w: boolean value %d", ErrInvalidPayload, v))
		return false
	}
	return v == 1
}

// u16 reads a little-endian uint16.
func (d *decBuf) u16() uint16 {
	b := d.take(2)
	if b == nil {
		return 0
	}
	return uint16(b[0]) | uint16(b[1])<<8
}

// u32 reads a little-endian uint32.
func (d *decBuf) u32() uint32 {
	b := d.take(4)
	if b == nil {
		return 0
	}
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
}

// u64 reads a little-endian uint64.
func (d *decBuf) u64() uint64 {
	b := d.take(8)
	if b == nil {
		return 0
	}
	var v uint64
	for i := 7; i >= 0; i-- {
		v = v<<8 | uint64(b[i])
	}
	return v
}

// i32 reads a little-endian two's-complement int32.
func (d *decBuf) i32() int32 { return int32(d.u32()) }

// rgb reads three color bytes.
func (d *decBuf) rgb() RGB {
	return RGB{R: d.u8(), G: d.u8(), B: d.u8()}
}

// str reads a u32 length and UTF-8 string, bounded by limit.
func (d *decBuf) str(limit int) string {
	n := d.u32()
	if d.err != nil {
		return ""
	}
	if uint64(n) > uint64(limit) {
		d.fail(fmt.Errorf("%w: string length %d exceeds %d", ErrInvalidPayload, n, limit))
		return ""
	}
	b := d.take(int(n))
	if b == nil {
		return ""
	}
	if !utf8.Valid(b) {
		d.fail(fmt.Errorf("%w: string field", ErrInvalidUTF8))
		return ""
	}
	return string(b)
}

// name reads a bounded name string.
func (d *decBuf) name() string { return d.str(MaxNameLen) }

// featureName reads a bounded, non-empty feature name.
func (d *decBuf) featureName() string {
	s := d.str(MaxFeatureNameLen)
	if d.err != nil {
		return ""
	}
	if s == "" {
		d.fail(fmt.Errorf("%w: empty feature name", ErrInvalidPayload))
		return ""
	}
	return s
}

// bytes reads a u32 length and raw bytes. The result is copied so it does not
// alias the frame buffer. A zero length decodes to nil.
func (d *decBuf) bytes() []byte {
	n := d.u32()
	if d.err != nil {
		return nil
	}
	if uint64(n) > uint64(len(d.b)-d.off) {
		d.fail(fmt.Errorf("%w: byte length %d exceeds remaining %d", ErrInvalidPayload, n, len(d.b)-d.off))
		return nil
	}
	if n == 0 {
		return nil
	}
	b := d.take(int(n))
	if b == nil {
		return nil
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out
}

// finish requires that the whole payload was consumed.
func (d *decBuf) finish() error {
	if d.err != nil {
		return d.err
	}
	if d.off != len(d.b) {
		return fmt.Errorf("%w: %d trailing bytes", ErrInvalidPayload, len(d.b)-d.off)
	}
	return nil
}
