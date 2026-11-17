package protocol

import (
	"errors"
	"fmt"
)

// Sentinel errors returned by the codec and negotiation helpers. Frame-level
// failures are fatal; some command failures are reported over the wire as a
// [Error] with a matching [ErrorCode].
var (
	// ErrMajorMismatch means the peers do not share a protocol major version.
	ErrMajorMismatch = errors.New("protocol: incompatible major version")
	// ErrFrameTooLarge means a frame length exceeds the receiver's limit.
	ErrFrameTooLarge = errors.New("protocol: frame too large")
	// ErrMalformedFrame means the header is short, the reserved bits are set
	// or a length is below the minimum.
	ErrMalformedFrame = errors.New("protocol: malformed frame")
	// ErrUnknownMessage means the message type is not in the protocol
	// registry.
	ErrUnknownMessage = errors.New("protocol: unknown message type")
	// ErrTruncatedFrame means the stream ended inside a frame.
	ErrTruncatedFrame = errors.New("protocol: truncated frame")
	// ErrInvalidPayload means a payload is short, has trailing bytes or an
	// out-of-range value.
	ErrInvalidPayload = errors.New("protocol: invalid payload")
	// ErrInvalidUTF8 means a string field is not valid UTF-8.
	ErrInvalidUTF8 = errors.New("protocol: invalid UTF-8")
	// ErrUnsupportedPayload means the message type is registered but its
	// payload codec belongs to a later milestone.
	ErrUnsupportedPayload = errors.New("protocol: message payload not implemented")
	// ErrNilMessage means a nil [Message] was written.
	ErrNilMessage = errors.New("protocol: nil message")
)

// ErrorCode is the machine-readable code carried by an ERROR message.
type ErrorCode uint16

// Baseline error codes. A future minor may add more; an unknown code is still
// decoded and surfaced as a [Error].
const (
	// CodeUnknown is the zero value and means no code was set.
	CodeUnknown ErrorCode = 0
	// CodeUnsupportedFeature means a message gated by a feature that was not
	// negotiated arrived.
	CodeUnsupportedFeature ErrorCode = 1
	// CodeUnsupportedMessage means the message type is not part of the
	// negotiated baseline.
	CodeUnsupportedMessage ErrorCode = 2
	// CodeBadRequest means the payload or command is invalid.
	CodeBadRequest ErrorCode = 3
	// CodeNotFound means a session, tab, pane or node id is unknown.
	CodeNotFound ErrorCode = 4
	// CodeNotController means the client is not the session controller.
	CodeNotController ErrorCode = 5
	// CodePolicyDenied means a client policy or the user denied the request.
	CodePolicyDenied ErrorCode = 6
	// CodeTimeout means a policy request or operation timed out.
	CodeTimeout ErrorCode = 7
	// CodeProtocol means the peer broke the framing or message contract.
	CodeProtocol ErrorCode = 8
	// CodeInternal means the peer failed internally.
	CodeInternal ErrorCode = 9
	// CodeShuttingDown means the core is shutting down.
	CodeShuttingDown ErrorCode = 10
)

// String returns the symbolic name of the code, or its numeric value for a code
// from a future minor.
func (c ErrorCode) String() string {
	switch c {
	case CodeUnknown:
		return "unknown"
	case CodeUnsupportedFeature:
		return "unsupported_feature"
	case CodeUnsupportedMessage:
		return "unsupported_message"
	case CodeBadRequest:
		return "bad_request"
	case CodeNotFound:
		return "not_found"
	case CodeNotController:
		return "not_controller"
	case CodePolicyDenied:
		return "policy_denied"
	case CodeTimeout:
		return "timeout"
	case CodeProtocol:
		return "protocol"
	case CodeInternal:
		return "internal"
	case CodeShuttingDown:
		return "shutting_down"
	default:
		return fmt.Sprintf("ErrorCode(%d)", uint16(c))
	}
}

// Error is an ERROR message and also a Go error. It is recoverable
// unless the code says otherwise; framing errors close the connection instead
// of being reported this way.
type Error struct {
	// Code is the machine-readable failure class.
	Code ErrorCode
	// Message is a human-readable description.
	Message string
	// RequestID correlates the error with the request that caused it. Zero
	// means the error is not tied to a request.
	RequestID RequestID
	// Retryable reports whether the sender may retry the operation.
	Retryable bool
}

// Error implements the error interface.
func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	return fmt.Sprintf("protocol: %s: %s", e.Code, e.Message)
}

// Type implements [Message].
func (e *Error) Type() MessageType { return TypeError }

// Encode implements [Message].
func (e *Error) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u16(uint16(e.Code))
	if err := enc.str(e.Message); err != nil {
		return nil, err
	}
	enc.u64(uint64(e.RequestID))
	enc.boolean(e.Retryable)
	return enc.b, nil
}

// DecodeError decodes an ERROR payload.
func DecodeError(payload []byte) (*Error, error) {
	dec := newDecBuf(payload)
	err := &Error{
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
	return err, nil
}
