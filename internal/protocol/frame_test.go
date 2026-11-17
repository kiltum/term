package protocol

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"
	"testing/iotest"
)

// rawFrame builds a wire frame without going through Writer, so tests can
// produce malformed and reserved-bit variants.
func rawFrame(messageType, flags, reserved0, reserved1 byte, payload []byte) []byte {
	buf := make([]byte, 0, HeaderLen+len(payload))
	buf = binary.LittleEndian.AppendUint32(buf, uint32(MinFrameLen+len(payload)))
	buf = append(buf, messageType, flags, reserved0, reserved1)
	buf = append(buf, payload...)
	return buf
}

func TestFrameRoundTrip(t *testing.T) {
	var wire bytes.Buffer
	writer := NewWriter(&wire, DefaultLimits())
	payload := []byte("hello")
	if err := writer.WriteFrame(TypePaneInput, payload); err != nil {
		t.Fatalf("WriteFrame: %v", err)
	}
	if wire.Len() != HeaderLen+len(payload) {
		t.Fatalf("wire length = %d, want %d", wire.Len(), HeaderLen+len(payload))
	}
	if got := binary.LittleEndian.Uint32(wire.Bytes()[:4]); got != MinFrameLen+uint32(len(payload)) {
		t.Fatalf("length field = %d", got)
	}
	if wire.Bytes()[5] != 0 || wire.Bytes()[6] != 0 || wire.Bytes()[7] != 0 {
		t.Fatalf("flags/reserved not zero: %v", wire.Bytes()[5:8])
	}

	reader := NewReader(bytes.NewReader(wire.Bytes()), DefaultLimits())
	frame, err := reader.ReadFrame()
	if err != nil {
		t.Fatalf("ReadFrame: %v", err)
	}
	if frame.Type != TypePaneInput {
		t.Fatalf("type = %s, want PANE_INPUT", frame.Type)
	}
	if !bytes.Equal(frame.Payload, payload) {
		t.Fatalf("payload = %q, want %q", frame.Payload, payload)
	}
	if frame.Flags != 0 {
		t.Fatalf("flags = %d, want 0", frame.Flags)
	}
}

func TestFrameEmptyPayload(t *testing.T) {
	var wire bytes.Buffer
	writer := NewWriter(&wire, DefaultLimits())
	if err := writer.WriteFrame(TypeDetach, nil); err != nil {
		t.Fatalf("WriteFrame: %v", err)
	}
	if got := binary.LittleEndian.Uint32(wire.Bytes()[:4]); got != MinFrameLen {
		t.Fatalf("length field = %d, want %d", got, MinFrameLen)
	}
	frame, err := NewReader(bytes.NewReader(wire.Bytes()), DefaultLimits()).ReadFrame()
	if err != nil {
		t.Fatalf("ReadFrame: %v", err)
	}
	if len(frame.Payload) != 0 {
		t.Fatalf("payload = %q, want empty", frame.Payload)
	}
}

func TestFrameChunkedRead(t *testing.T) {
	wire := rawFrame(byte(TypePaneFocus), 0, 0, 0, []byte{1, 2, 3, 4})
	reader := NewReader(iotest.OneByteReader(bytes.NewReader(wire)), DefaultLimits())
	frame, err := reader.ReadFrame()
	if err != nil {
		t.Fatalf("ReadFrame: %v", err)
	}
	if !bytes.Equal(frame.Payload, []byte{1, 2, 3, 4}) {
		t.Fatalf("payload = %v", frame.Payload)
	}
}

func TestReaderCleanEOF(t *testing.T) {
	_, err := NewReader(bytes.NewReader(nil), DefaultLimits()).ReadFrame()
	if !errors.Is(err, io.EOF) {
		t.Fatalf("error = %v, want io.EOF", err)
	}
}

func TestReaderTruncated(t *testing.T) {
	tests := []struct {
		name string
		wire []byte
	}{
		{"partial length", []byte{1, 0}},
		{"length only", binary.LittleEndian.AppendUint32(nil, MinFrameLen)},
		{"partial type header", rawFrame(byte(TypeDetach), 0, 0, 0, nil)[:6]},
		{"partial body", rawFrame(byte(TypePaneInput), 0, 0, 0, []byte{1, 2, 3})[:HeaderLen+1]},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := NewReader(bytes.NewReader(test.wire), DefaultLimits()).ReadFrame()
			if !errors.Is(err, ErrTruncatedFrame) {
				t.Fatalf("error = %v, want ErrTruncatedFrame", err)
			}
		})
	}
}

func TestReaderOversizedLength(t *testing.T) {
	wire := binary.LittleEndian.AppendUint32(nil, MaxFrame+1)
	_, err := NewReader(bytes.NewReader(wire), DefaultLimits()).ReadFrame()
	if !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("error = %v, want ErrFrameTooLarge", err)
	}
}

func TestReaderSmallerLimit(t *testing.T) {
	limits := DefaultLimits()
	limits.MaxFrame = 16
	wire := rawFrame(byte(TypePaneInput), 0, 0, 0, bytes.Repeat([]byte{'x'}, 13))
	reader := NewReader(bytes.NewReader(wire), limits)
	if reader.MaxFrame() != 16 {
		t.Fatalf("MaxFrame = %d, want 16", reader.MaxFrame())
	}

	if _, err := reader.ReadFrame(); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("error = %v, want ErrFrameTooLarge", err)
	}
}

func TestReaderLengthBelowMinimum(t *testing.T) {
	wire := binary.LittleEndian.AppendUint32(nil, MinFrameLen-1)
	_, err := NewReader(bytes.NewReader(wire), DefaultLimits()).ReadFrame()
	if !errors.Is(err, ErrMalformedFrame) {
		t.Fatalf("error = %v, want ErrMalformedFrame", err)
	}
}

func TestReaderReservedBits(t *testing.T) {
	tests := []struct {
		name      string
		flags     byte
		reserved0 byte
		reserved1 byte
	}{
		{"flags", 1, 0, 0},
		{"reserved0", 0, 1, 0},
		{"reserved1", 0, 0, 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			wire := rawFrame(byte(TypeDetach), test.flags, test.reserved0, test.reserved1, nil)
			_, err := NewReader(bytes.NewReader(wire), DefaultLimits()).ReadFrame()
			if !errors.Is(err, ErrMalformedFrame) {
				t.Fatalf("error = %v, want ErrMalformedFrame", err)
			}
		})
	}
}

func TestReaderUnknownType(t *testing.T) {
	const unknown MessageType = 0xEE
	wire := rawFrame(byte(unknown), 0, 0, 0, []byte{1})
	_, err := NewReader(bytes.NewReader(wire), DefaultLimits()).ReadFrame()
	if !errors.Is(err, ErrUnknownMessage) {
		t.Fatalf("error = %v, want ErrUnknownMessage", err)
	}

	reader := NewReader(bytes.NewReader(wire), DefaultLimits())
	reader.SetAllowUnknownTypes(true)
	frame, err := reader.ReadFrame()
	if err != nil {
		t.Fatalf("ReadFrame with unknown allowed: %v", err)
	}
	if frame.Type != unknown || !bytes.Equal(frame.Payload, []byte{1}) {
		t.Fatalf("frame = %+v", frame)
	}
}

func TestWriterRejectsOversizedPayload(t *testing.T) {
	limits := DefaultLimits()
	limits.MaxFrame = 64
	var wire bytes.Buffer
	writer := NewWriter(&wire, limits)

	if err := writer.WriteFrame(TypePaneInput, bytes.Repeat([]byte{'x'}, 61)); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("error = %v, want ErrFrameTooLarge", err)
	}
	if wire.Len() != 0 {
		t.Fatalf("wrote %d bytes for a rejected frame", wire.Len())
	}
	if err := writer.WriteFrame(TypePaneInput, bytes.Repeat([]byte{'x'}, 60)); err != nil {
		t.Fatalf("exact-limit frame rejected: %v", err)
	}
}

func TestWriterRejectsUnknownType(t *testing.T) {
	var wire bytes.Buffer
	writer := NewWriter(&wire, DefaultLimits())
	if err := writer.WriteFrame(MessageType(0xEE), nil); !errors.Is(err, ErrUnknownMessage) {
		t.Fatalf("error = %v, want ErrUnknownMessage", err)
	}
}

func TestWriterNilMessage(t *testing.T) {
	var wire bytes.Buffer
	writer := NewWriter(&wire, DefaultLimits())
	if err := writer.WriteMessage(nil); !errors.Is(err, ErrNilMessage) {
		t.Fatalf("error = %v, want ErrNilMessage", err)
	}
}

func TestReaderWriterMessageRoundTrip(t *testing.T) {
	var wire bytes.Buffer
	writer := NewWriter(&wire, DefaultLimits())
	want := &PaneFocus{PaneID: 42, Focused: true}
	if err := writer.WriteMessage(want); err != nil {
		t.Fatalf("WriteMessage: %v", err)
	}
	got, err := NewReader(bytes.NewReader(wire.Bytes()), DefaultLimits()).ReadMessage()
	if err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}
	focus, ok := got.(*PaneFocus)
	if !ok {
		t.Fatalf("message type = %T, want *PaneFocus", got)
	}
	if focus.PaneID != want.PaneID || focus.Focused != want.Focused {
		t.Fatalf("message = %+v, want %+v", focus, want)
	}
}

func TestFrameLimitClamping(t *testing.T) {
	if got := NewReader(nil, Limits{MaxFrame: 0}).MaxFrame(); got != MaxFrame {
		t.Fatalf("zero limit = %d, want %d", got, MaxFrame)
	}
	if got := NewReader(nil, Limits{MaxFrame: MaxFrame + 1}).MaxFrame(); got != MaxFrame {
		t.Fatalf("over limit = %d, want %d", got, MaxFrame)
	}
	if got := NewWriter(nil, Limits{MaxFrame: 100}).MaxFrame(); got != 100 {
		t.Fatalf("small limit = %d, want 100", got)
	}
}

func TestMessageTypeRegistry(t *testing.T) {
	if !TypeHello.Valid() {
		t.Fatal("HELLO not registered")
	}
	if MessageInvalid.Valid() {
		t.Fatal("zero message type is valid")
	}
	if MessageType(0xEE).Valid() {
		t.Fatal("unregistered message type is valid")
	}
	if got := TypeHello.String(); got != "HELLO" {
		t.Fatalf("String = %q", got)
	}
	if got := MessageType(0xEE).String(); got != "MessageType(238)" {
		t.Fatalf("String = %q", got)
	}
}
