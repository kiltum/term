package protocol

import "fmt"

// Direct file transfer (ADR 0022). One transfer runs on its own connection,
// attached with AttachTransfer or an input mode, and moves one regular file.
// Chunks are acknowledged one at a time, so neither side buffers a whole file.

// MaxTransferSize bounds one transfer so a request cannot exhaust disk or
// memory by declaring a huge size.
const MaxTransferSize uint64 = 4 << 30

// FilePut starts an upload. The core replies with FileAck{Offset: 0} when it is
// ready for chunks, then one ack per chunk, and FileAck{Done: true} after it
// verifies size and hash and renames the temporary file.
type FilePut struct {
	RequestID uint64
	SessionID SessionID
	Path      string
	Mode      uint32
	Size      uint64
	SHA256    [32]byte
}

// Type implements [Message].
func (*FilePut) Type() MessageType { return TypeFilePut }

// Encode implements [Message].
func (m *FilePut) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(m.RequestID)
	enc.u64(uint64(m.SessionID))
	if err := enc.name(m.Path); err != nil {
		return nil, err
	}
	enc.u32(m.Mode)
	enc.u64(m.Size)
	if err := enc.bytes(m.SHA256[:]); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodeFilePut decodes a FILE_PUT payload.
func DecodeFilePut(payload []byte) (*FilePut, error) {
	dec := newDecBuf(payload)
	m := &FilePut{
		RequestID: dec.u64(),
		SessionID: SessionID(dec.u64()),
		Path:      dec.name(),
		Mode:      dec.u32(),
		Size:      dec.u64(),
	}
	copy(m.SHA256[:], dec.bytes())
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// FileGet starts a download. The core replies with FileBegin, chunks and a
// final FileAck{Done: true, SHA256}.
type FileGet struct {
	RequestID uint64
	SessionID SessionID
	Path      string
}

// Type implements [Message].
func (*FileGet) Type() MessageType { return TypeFileGet }

// Encode implements [Message].
func (m *FileGet) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(m.RequestID)
	enc.u64(uint64(m.SessionID))
	if err := enc.name(m.Path); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodeFileGet decodes a FILE_GET payload.
func DecodeFileGet(payload []byte) (*FileGet, error) {
	dec := newDecBuf(payload)
	m := &FileGet{
		RequestID: dec.u64(),
		SessionID: SessionID(dec.u64()),
		Path:      dec.name(),
	}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// FileBegin announces a download's size and mode.
type FileBegin struct {
	RequestID uint64
	Size      uint64
	Mode      uint32
}

// Type implements [Message].
func (*FileBegin) Type() MessageType { return TypeFileBegin }

// Encode implements [Message].
func (m *FileBegin) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(m.RequestID)
	enc.u64(m.Size)
	enc.u32(m.Mode)
	return enc.bounded()
}

// DecodeFileBegin decodes a FILE_BEGIN payload.
func DecodeFileBegin(payload []byte) (*FileBegin, error) {
	dec := newDecBuf(payload)
	m := &FileBegin{RequestID: dec.u64(), Size: dec.u64(), Mode: dec.u32()}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// FileData carries one chunk. Offset is the absolute file offset of Data.
type FileData struct {
	RequestID uint64
	Offset    uint64
	Data      []byte
}

// Type implements [Message].
func (*FileData) Type() MessageType { return TypeFileData }

// Encode implements [Message].
func (m *FileData) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(m.RequestID)
	enc.u64(m.Offset)
	if err := enc.bytes(m.Data); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodeFileData decodes a FILE_DATA payload.
func DecodeFileData(payload []byte) (*FileData, error) {
	dec := newDecBuf(payload)
	m := &FileData{RequestID: dec.u64(), Offset: dec.u64(), Data: dec.bytes()}
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// FileAck acknowledges a chunk or the transfer. Offset is the number of bytes
// the sender has accepted; Done means the transfer is complete. SHA256 is set
// on a completed download and Error on any failure.
type FileAck struct {
	RequestID uint64
	Offset    uint64
	Done      bool
	SHA256    [32]byte
	Error     string
}

// Type implements [Message].
func (*FileAck) Type() MessageType { return TypeFileAck }

// Encode implements [Message].
func (m *FileAck) Encode() ([]byte, error) {
	enc := &encBuf{}
	enc.u64(m.RequestID)
	enc.u64(m.Offset)
	enc.boolean(m.Done)
	if err := enc.bytes(m.SHA256[:]); err != nil {
		return nil, err
	}
	if err := enc.name(m.Error); err != nil {
		return nil, err
	}
	return enc.bounded()
}

// DecodeFileAck decodes a FILE_ACK payload. The SHA-256 field is fixed-length:
// a peer that sends any other length is rejected rather than truncated.
func DecodeFileAck(payload []byte) (*FileAck, error) {
	dec := newDecBuf(payload)
	m := &FileAck{
		RequestID: dec.u64(),
		Offset:    dec.u64(),
		Done:      dec.boolean(),
	}
	sum := dec.bytes()
	if dec.err != nil {
		return nil, dec.err
	}
	if len(sum) != len(m.SHA256) {
		return nil, fmt.Errorf("%w: FILE_ACK sha256 is %d bytes, want %d", ErrInvalidPayload, len(sum), len(m.SHA256))
	}
	copy(m.SHA256[:], sum)
	m.Error = dec.name()
	if dec.err != nil {
		return nil, dec.err
	}
	if err := dec.finish(); err != nil {
		return nil, err
	}
	return m, nil
}

// FileError builds a FileAck carrying a failure.
func FileError(requestID uint64, format string, args ...any) *FileAck {
	return &FileAck{RequestID: requestID, Error: fmt.Sprintf(format, args...)}
}
