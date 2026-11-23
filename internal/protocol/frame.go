package protocol

import (
	"encoding/binary"
	"fmt"
	"io"
	"sync"
)

// Wire framing constants.
const (
	// Magic marks the start of every HELLO payload. It is not a frame-level
	// marker and is never sent before other message types.
	Magic = "TERMIPC\x00"
	// HeaderLen is the fixed frame header size: a u32 payload length followed
	// by u8 type, u8 flags and two reserved bytes.
	HeaderLen = 8
	// MinFrameLen is the smallest valid payload length. It covers the type,
	// flags and reserved bytes.
	MinFrameLen = 4
	// MaxFrame is the absolute cap on payload_len, including the type header.
	// Larger terminal state is chunked into row or block frames, except one
	// inline image, which may be up to MaxImagePayload plus metadata.
	MaxFrame uint32 = 36 << 20
	// MaxImagePayload matches the vt per-image byte cap.
	MaxImagePayload uint32 = 32 << 20
)

// MessageType identifies a protocol message. The values are part of the
// baseline and are frozen within a major version.
type MessageType uint8

// Message type registry. Client-to-core commands are grouped first, then
// core-to-client messages.
const (
	// MessageInvalid is not a valid message type.
	MessageInvalid MessageType = 0

	// TypeHello opens a client/core handshake.
	TypeHello MessageType = 1
	// TypeHelloOK answers a HELLO.
	TypeHelloOK MessageType = 2
	// TypeListSessions requests session summaries.
	TypeListSessions MessageType = 3
	// TypeCreateSession creates a session with one pane.
	TypeCreateSession MessageType = 4
	// TypeAttach attaches this client to a session.
	TypeAttach MessageType = 5
	// TypeDetach detaches this client without touching the PTY.
	TypeDetach MessageType = 6
	// TypeCreateTab creates a tab with one pane.
	TypeCreateTab MessageType = 7
	// TypeSplitPane splits a pane.
	TypeSplitPane MessageType = 8
	// TypeClosePane closes a pane and its PTY.
	TypeClosePane MessageType = 9
	// TypeCloseTab closes a tab and its panes.
	TypeCloseTab MessageType = 10
	// TypeMovePane moves a pane to another tab. Optional in M6.1.
	TypeMovePane MessageType = 11
	// TypeSetRatio updates a split ratio.
	TypeSetRatio MessageType = 12
	// TypeSetActivePane selects the active pane of a session.
	TypeSetActivePane MessageType = 13
	// TypeSetController promotes a client to controller.
	TypeSetController MessageType = 14
	// TypeSetPaneSize resizes a pane's grid.
	TypeSetPaneSize MessageType = 15
	// TypePaneInput writes encoded input bytes to a pane.
	TypePaneInput MessageType = 16
	// TypePaneFocus is reserved for wire compatibility. Focus reporting is
	// encoded as input bytes by clients, so the core rejects this message.
	TypePaneFocus MessageType = 17
	// TypeSetQueryBaseline updates the controller's query baseline.
	TypeSetQueryBaseline MessageType = 18
	// TypePaneScrollRequest requests scrollback rows.
	TypePaneScrollRequest MessageType = 19
	// TypePolicyReply answers a POLICY_REQUEST.
	TypePolicyReply MessageType = 20
	// TypeShutdown ends sessions and exits the core.
	TypeShutdown MessageType = 21
	// TypeSetActiveTab selects the active tab of a session. It is numbered
	// after the original command block so existing types stay frozen.
	TypeSetActiveTab MessageType = 22
	// TypeCreateSessionEx creates a session with an explicit worker config.
	// The core advertises the "session-config" feature before a client uses it.
	TypeCreateSessionEx MessageType = 23
	// TypeListSessionMeta requests session metadata (titles, directories and
	// optional previews). The core advertises "session-metadata" before a
	// client uses it.
	TypeListSessionMeta MessageType = 24
	// TypeRenameSession changes a session's display name. It is gated by the
	// "session-metadata" feature.
	TypeRenameSession MessageType = 25
	// TypeListSessionProgram requests program-status aggregates. The core
	// advertises "program-status" before a client uses it.
	TypeListSessionProgram MessageType = 26
	// TypeDeleteSession force-removes a session and kills its panes. The core
	// advertises "session-delete" before a client uses it.
	TypeDeleteSession MessageType = 27

	// TypeSessionList is the SESSION_LIST reply.
	TypeSessionList MessageType = 30
	// TypeAttached is the ATTACHED reply.
	TypeAttached MessageType = 31
	// TypeTopology is a full tab/pane tree update.
	TypeTopology MessageType = 32
	// TypePaneChanged reports pane liveness.
	TypePaneChanged MessageType = 33
	// TypePaneFull starts a full pane snapshot.
	TypePaneFull MessageType = 34
	// TypePaneDamage reports damaged rows.
	TypePaneDamage MessageType = 35
	// TypePaneRows carries row blocks.
	TypePaneRows MessageType = 36
	// TypePaneState carries cursor/mode/palette deltas.
	TypePaneState MessageType = 37
	// TypePaneHistory carries scrollback rows.
	TypePaneHistory MessageType = 38
	// TypeEvent carries a pane event.
	TypeEvent MessageType = 39
	// TypePolicyRequest asks the controller for a policy decision.
	TypePolicyRequest MessageType = 40
	// TypeSessionClosed reports that a session ended.
	TypeSessionClosed MessageType = 41
	// TypeError is a protocol or command failure.
	TypeError MessageType = 42
	// TypeSessionMetaList is the SESSION_META_LIST reply.
	TypeSessionMetaList MessageType = 43
	// TypeSessionRenamed reports a session display-name change.
	TypeSessionRenamed MessageType = 44
	// TypeSessionProgramList is the SESSION_PROGRAM_LIST reply.
	TypeSessionProgramList MessageType = 45
	// TypePaneProgram replaces one pane's full program-status record set.
	// The program-status feature gates it.
	TypePaneProgram MessageType = 46

	// Core ↔ worker messages occupy the 64..80 block. It is deliberately
	// disjoint from the client/core block above (1..42), so one registry can
	// describe both directions without renumbering existing messages. Worker
	// connections use the same framing and limit rules.

	// TypeWorkerInit starts a pane worker and carries its session config.
	TypeWorkerInit MessageType = 64
	// TypeWorkerReady reports that the worker's PTY started.
	TypeWorkerReady MessageType = 65
	// TypeWorkerInput writes encoded input bytes to the worker's PTY.
	TypeWorkerInput MessageType = 66
	// TypeWorkerResize resizes the worker's grid and pixel dimensions.
	TypeWorkerResize MessageType = 67
	// TypeWorkerSnapshotRequest asks for a full pane snapshot.
	TypeWorkerSnapshotRequest MessageType = 68
	// TypeWorkerHistoryRequest asks for a page of scrollback rows.
	TypeWorkerHistoryRequest MessageType = 69
	// TypeWorkerPolicyReply answers an event that requested a policy decision.
	TypeWorkerPolicyReply MessageType = 70
	// TypeWorkerSetInterest turns the damage stream on or off.
	TypeWorkerSetInterest MessageType = 71
	// TypeWorkerShutdown asks the worker to close its PTY and exit.
	TypeWorkerShutdown MessageType = 72
	// TypeWorkerFull is a complete pane snapshot.
	TypeWorkerFull MessageType = 73
	// TypeWorkerDamage carries damaged visible rows and current state.
	TypeWorkerDamage MessageType = 74
	// TypeWorkerRows carries a history page or additional rows.
	TypeWorkerRows MessageType = 75
	// TypeWorkerState carries state with no row data.
	TypeWorkerState MessageType = 76
	// TypeWorkerEvent carries a terminal side effect for the core/client.
	TypeWorkerEvent MessageType = 77
	// TypeWorkerExit reports the child's exit status and signal.
	TypeWorkerExit MessageType = 78
	// TypeWorkerError reports a recoverable worker failure.
	TypeWorkerError MessageType = 79
	// TypeWorkerFatal reports a startup failure; the worker then exits.
	TypeWorkerFatal MessageType = 80
	// TypeWorkerPreviewRequest asks for a sampled visible-grid preview.
	TypeWorkerPreviewRequest MessageType = 81
	// TypeWorkerPreview is the reply to a preview request.
	TypeWorkerPreview MessageType = 82
	// TypeWorkerProgram replaces one pane's full program-status record set.
	TypeWorkerProgram MessageType = 83
	// TypeWorkerQueryBaseline carries the controller's query baseline to a
	// pane worker so terminal colour/cursor queries answer from the client's
	// theme rather than the core's built-in defaults.
	TypeWorkerQueryBaseline MessageType = 84
	// TypeWorkerQuiesce asks a worker to stop sending frames at a boundary so
	// its channel can be handed to another core (ADR 0020).
	TypeWorkerQuiesce MessageType = 85
	// TypeWorkerQuiesced acknowledges that no more frames will be written.
	TypeWorkerQuiesced MessageType = 86
	// TypeWorkerAdopt transfers ownership of a quiesced worker to a new core.
	TypeWorkerAdopt MessageType = 87
	// TypeWorkerAdopted acknowledges adoption and resumes output.
	TypeWorkerAdopted MessageType = 88
	// TypeWorkerResume cancels a quiesce when a handoff is aborted.
	TypeWorkerResume MessageType = 89
	// TypeWorkerPing and TypeWorkerPong are liveness probes.
	TypeWorkerPing MessageType = 90
	TypeWorkerPong MessageType = 91
	// TypeWorkerSetScrollback changes a live pane's retained scrollback after a
	// session config reload.
	TypeWorkerSetScrollback MessageType = 92
	// TypeHandoff tells clients that the core is being replaced and they
	// should reconnect (ADR 0020).
	TypeHandoff MessageType = 47
	// TypeHandoffRequest asks a core to hand its sessions to a takeover
	// process. It is the first frame on a fresh connection, before HELLO.
	TypeHandoffRequest MessageType = 48
	// TypeHandoffState carries the workspace blob; the listener and worker
	// descriptors travel as SCM_RIGHTS ancillary data.
	TypeHandoffState MessageType = 49
	// TypeHandoffAck confirms that the takeover adopted every worker.
	TypeHandoffAck MessageType = 50
	// TypeHandoffAbort cancels a handoff and resumes the old core.
	TypeHandoffAbort MessageType = 51
	// TypeGetSessionConfig asks for a session's resolved worker config.
	TypeGetSessionConfig MessageType = 52
	// TypeSessionConfig is the resolved config reply.
	TypeSessionConfig MessageType = 53
	// TypeFilePut starts an upload into a session directory.
	TypeFilePut MessageType = 54
	// TypeFileGet starts a download from a session directory.
	TypeFileGet MessageType = 55
	// TypeFileBegin announces a download's size and mode.
	TypeFileBegin MessageType = 56
	// TypeFileData carries one file chunk in either direction.
	TypeFileData MessageType = 57
	// TypeFileAck acknowledges a chunk, completion or failure.
	TypeFileAck MessageType = 58
)

// messageTypeNames maps a registered type to its protocol name. It is immutable
// after package initialization.
var messageTypeNames = map[MessageType]string{
	TypeHello:                 "HELLO",
	TypeHelloOK:               "HELLO_OK",
	TypeListSessions:          "LIST_SESSIONS",
	TypeCreateSession:         "CREATE_SESSION",
	TypeAttach:                "ATTACH",
	TypeDetach:                "DETACH",
	TypeCreateTab:             "CREATE_TAB",
	TypeSplitPane:             "SPLIT_PANE",
	TypeClosePane:             "CLOSE_PANE",
	TypeCloseTab:              "CLOSE_TAB",
	TypeMovePane:              "MOVE_PANE",
	TypeSetRatio:              "SET_RATIO",
	TypeSetActivePane:         "SET_ACTIVE_PANE",
	TypeSetActiveTab:          "SET_ACTIVE_TAB",
	TypeCreateSessionEx:       "CREATE_SESSION_EX",
	TypeListSessionMeta:       "LIST_SESSION_META",
	TypeRenameSession:         "RENAME_SESSION",
	TypeListSessionProgram:    "LIST_SESSION_PROGRAM",
	TypeDeleteSession:         "DELETE_SESSION",
	TypeSetController:         "SET_CONTROLLER",
	TypeSetPaneSize:           "SET_PANE_SIZE",
	TypePaneInput:             "PANE_INPUT",
	TypePaneFocus:             "PANE_FOCUS",
	TypeSetQueryBaseline:      "SET_QUERY_BASELINE",
	TypePaneScrollRequest:     "PANE_SCROLL_REQUEST",
	TypePolicyReply:           "POLICY_REPLY",
	TypeShutdown:              "SHUTDOWN",
	TypeSessionList:           "SESSION_LIST",
	TypeAttached:              "ATTACHED",
	TypeTopology:              "TOPOLOGY",
	TypePaneChanged:           "PANE_CHANGED",
	TypePaneFull:              "PANE_FULL",
	TypePaneDamage:            "PANE_DAMAGE",
	TypePaneRows:              "PANE_ROWS",
	TypePaneState:             "PANE_STATE",
	TypePaneHistory:           "PANE_HISTORY",
	TypeEvent:                 "EVENT",
	TypePolicyRequest:         "POLICY_REQUEST",
	TypeSessionClosed:         "SESSION_CLOSED",
	TypeError:                 "ERROR",
	TypeSessionMetaList:       "SESSION_META_LIST",
	TypeSessionRenamed:        "SESSION_RENAMED",
	TypeSessionProgramList:    "SESSION_PROGRAM_LIST",
	TypePaneProgram:           "PANE_PROGRAM",
	TypeWorkerInit:            "WORKER_INIT",
	TypeWorkerReady:           "WORKER_READY",
	TypeWorkerInput:           "WORKER_INPUT",
	TypeWorkerResize:          "WORKER_RESIZE",
	TypeWorkerSnapshotRequest: "WORKER_SNAPSHOT_REQUEST",
	TypeWorkerHistoryRequest:  "WORKER_HISTORY_REQUEST",
	TypeWorkerPolicyReply:     "WORKER_POLICY_REPLY",
	TypeWorkerSetInterest:     "WORKER_SET_INTEREST",
	TypeWorkerShutdown:        "WORKER_SHUTDOWN",
	TypeWorkerFull:            "WORKER_FULL",
	TypeWorkerDamage:          "WORKER_DAMAGE",
	TypeWorkerRows:            "WORKER_ROWS",
	TypeWorkerState:           "WORKER_STATE",
	TypeWorkerEvent:           "WORKER_EVENT",
	TypeWorkerExit:            "WORKER_EXIT",
	TypeWorkerError:           "WORKER_ERROR",
	TypeWorkerFatal:           "WORKER_FATAL",
	TypeWorkerPreviewRequest:  "WORKER_PREVIEW_REQUEST",
	TypeWorkerPreview:         "WORKER_PREVIEW",
	TypeWorkerProgram:         "WORKER_PROGRAM",
	TypeWorkerQueryBaseline:   "WORKER_QUERY_BASELINE",
	TypeWorkerQuiesce:         "WORKER_QUIESCE",
	TypeWorkerQuiesced:        "WORKER_QUIESCED",
	TypeWorkerAdopt:           "WORKER_ADOPT",
	TypeWorkerAdopted:         "WORKER_ADOPTED",
	TypeWorkerResume:          "WORKER_RESUME",
	TypeWorkerPing:            "WORKER_PING",
	TypeWorkerPong:            "WORKER_PONG",
	TypeWorkerSetScrollback:   "WORKER_SET_SCROLLBACK",
	TypeHandoff:               "HANDOFF",
	TypeHandoffRequest:        "HANDOFF_REQUEST",
	TypeHandoffState:          "HANDOFF_STATE",
	TypeHandoffAck:            "HANDOFF_ACK",
	TypeHandoffAbort:          "HANDOFF_ABORT",
	TypeGetSessionConfig:      "GET_SESSION_CONFIG",
	TypeSessionConfig:         "SESSION_CONFIG",
	TypeFilePut:               "FILE_PUT",
	TypeFileGet:               "FILE_GET",
	TypeFileBegin:             "FILE_BEGIN",
	TypeFileData:              "FILE_DATA",
	TypeFileAck:               "FILE_ACK",
}

// Valid reports whether the type is registered in the protocol.
func (t MessageType) Valid() bool {
	_, ok := messageTypeNames[t]
	return ok
}

// String returns the protocol name of the message type, or a numeric value for
// an unregistered type.
func (t MessageType) String() string {
	if name, ok := messageTypeNames[t]; ok {
		return name
	}
	return fmt.Sprintf("MessageType(%d)", uint8(t))
}

// Message is a protocol payload with a stable message type. Encode returns the
// payload only; the frame header is added by [Writer].
type Message interface {
	// Type returns the message type this payload travels in.
	Type() MessageType
	// Encode serializes the payload. The result is bounded by the caller's
	// frame limit when written.
	Encode() ([]byte, error)
}

// Frame is one decoded wire frame. Flags is always zero for a frame accepted by
// [Reader], because non-zero flags and reserved bytes are rejected.
type Frame struct {
	// Type is the message type.
	Type MessageType
	// Flags is the flags byte. It must be zero.
	Flags uint8
	// Payload is the message payload without the type header.
	Payload []byte
}

// Reader reads frames from a stream. It is not safe for concurrent use.
type Reader struct {
	r            io.Reader
	maxFrame     uint32
	allowUnknown bool
}

// NewReader returns a Reader that enforces the frame limit in limits. A zero or
// over-large limit is clamped to [MaxFrame].
func NewReader(r io.Reader, limits Limits) *Reader {
	return &Reader{r: r, maxFrame: effectiveMaxFrame(limits.MaxFrame)}
}

// SetAllowUnknownTypes controls whether an unregistered message type is
// accepted. It is false by default, because an unknown type is a protocol
// error; it exists for diagnostics and forward-compatible probes.
func (r *Reader) SetAllowUnknownTypes(allow bool) { r.allowUnknown = allow }

// MaxFrame returns the frame limit this Reader enforces.
func (r *Reader) MaxFrame() uint32 { return r.maxFrame }

// ReadFrame reads the next frame. A clean end of stream returns io.EOF. Short
// headers and bodies return an error wrapping [ErrTruncatedFrame]; an
// out-of-range length returns [ErrFrameTooLarge]; non-zero flags or reserved
// bytes return [ErrMalformedFrame]; an unregistered type returns
// [ErrUnknownMessage] unless unknown types were allowed.
func (r *Reader) ReadFrame() (Frame, error) {
	var header [HeaderLen]byte

	if _, err := io.ReadFull(r.r, header[:4]); err != nil {
		if err == io.EOF {
			return Frame{}, io.EOF
		}
		if err == io.ErrUnexpectedEOF {
			return Frame{}, fmt.Errorf("%w: length header", ErrTruncatedFrame)
		}
		return Frame{}, fmt.Errorf("protocol: read frame length: %w", err)
	}

	length := binary.LittleEndian.Uint32(header[:4])
	if length < MinFrameLen {
		return Frame{}, fmt.Errorf("%w: length %d below minimum %d", ErrMalformedFrame, length, MinFrameLen)
	}
	if length > r.maxFrame {
		return Frame{}, fmt.Errorf("%w: length %d exceeds limit %d", ErrFrameTooLarge, length, r.maxFrame)
	}

	if _, err := io.ReadFull(r.r, header[4:]); err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return Frame{}, fmt.Errorf("%w: type header", ErrTruncatedFrame)
		}
		return Frame{}, fmt.Errorf("protocol: read frame type: %w", err)
	}

	flags := header[5]
	if flags != 0 || header[6] != 0 || header[7] != 0 {
		return Frame{}, fmt.Errorf("%w: flags or reserved bytes set", ErrMalformedFrame)
	}

	messageType := MessageType(header[4])
	if !r.allowUnknown && !messageType.Valid() {
		return Frame{}, fmt.Errorf("%w: %d", ErrUnknownMessage, uint8(messageType))
	}

	payload := make([]byte, int(length-MinFrameLen))
	if _, err := io.ReadFull(r.r, payload); err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return Frame{}, fmt.Errorf("%w: body", ErrTruncatedFrame)
		}
		return Frame{}, fmt.Errorf("protocol: read frame body: %w", err)
	}

	return Frame{Type: messageType, Flags: flags, Payload: payload}, nil
}

// ReadMessage reads one frame and decodes its payload with [DecodeMessage].
func (r *Reader) ReadMessage() (Message, error) {
	frame, err := r.ReadFrame()
	if err != nil {
		return nil, err
	}
	return DecodeMessage(frame.Type, frame.Payload)
}

// Writer writes frames to a stream. It serializes whole frames, so concurrent
// callers cannot interleave a header and payload.
type Writer struct {
	mu       sync.Mutex
	w        io.Writer
	maxFrame uint32
	limits   Limits
}

// NewWriter returns a Writer that respects the peer's frame limit. A zero or
// over-large limit is clamped to [MaxFrame].
func NewWriter(w io.Writer, limits Limits) *Writer {
	return &Writer{w: w, maxFrame: effectiveMaxFrame(limits.MaxFrame), limits: limits}
}

// MaxFrame returns the frame limit this Writer enforces.
func (w *Writer) MaxFrame() uint32 { return w.maxFrame }

// WriteFrame writes one frame with zero flags and reserved bytes. It rejects an
// unregistered type and a payload that would exceed the frame limit.
func (w *Writer) WriteFrame(messageType MessageType, payload []byte) error {
	if !messageType.Valid() {
		return fmt.Errorf("%w: %d", ErrUnknownMessage, uint8(messageType))
	}
	frame, err := EncodeFrame(messageType, payload, w.maxFrame)
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := writeFull(w.w, frame); err != nil {
		return fmt.Errorf("protocol: write frame: %w", err)
	}
	return nil
}

// EncodeFrame builds one frame (header and payload) for a transport that needs
// to send ancillary data with it, such as the handoff descriptor transfer.
func EncodeFrame(messageType MessageType, payload []byte, maxFrame uint32) ([]byte, error) {
	if !messageType.Valid() {
		return nil, fmt.Errorf("%w: %d", ErrUnknownMessage, uint8(messageType))
	}
	limit := effectiveMaxFrame(maxFrame)
	frameLen := uint64(len(payload)) + MinFrameLen
	if frameLen > uint64(limit) {
		return nil, fmt.Errorf("%w: length %d exceeds limit %d", ErrFrameTooLarge, frameLen, limit)
	}
	frame := make([]byte, HeaderLen+len(payload))
	binary.LittleEndian.PutUint32(frame[:4], uint32(frameLen))
	frame[4] = byte(messageType)
	copy(frame[HeaderLen:], payload)
	return frame, nil
}

// WriteMessage encodes and writes a message. Payload caps the peer advertised
// in its handshake limits are enforced before framing.
func (w *Writer) WriteMessage(m Message) error {
	if m == nil {
		return ErrNilMessage
	}
	payload, err := m.Encode()
	if err != nil {
		return err
	}
	if err := w.checkPeerLimits(m, payload); err != nil {
		return err
	}
	return w.WriteFrame(m.Type(), payload)
}

// checkPeerLimits rejects a message whose payload exceeds a cap the peer
// advertised. MaxRowsPerFrame is advisory: snapshots, damage blocks and history
// pages are not chunked by that value yet, so enforcing it would reject
// legitimate large panes. It becomes enforceable once the sender chunks frames.
func (w *Writer) checkPeerLimits(m Message, payload []byte) error {
	if limit := w.limits.MaxSnapshotBytes; limit != 0 {
		switch m.(type) {
		case *PaneFull, *WorkerFull:
			if uint64(len(payload)) > uint64(limit) {
				return fmt.Errorf("%w: snapshot payload %d exceeds peer limit %d", ErrFrameTooLarge, len(payload), limit)
			}
		}
	}
	if limit := w.limits.MaxImageBytes; limit != 0 {
		var data []byte
		switch msg := m.(type) {
		case *Event:
			if msg.Event.Image != nil {
				data = msg.Event.Image.Data
			}
		case *WorkerEvent:
			if msg.Event.Image != nil {
				data = msg.Event.Image.Data
			}
		}
		if uint64(len(data)) > uint64(limit) {
			return fmt.Errorf("%w: image payload %d exceeds peer limit %d", ErrFrameTooLarge, len(data), limit)
		}
	}
	return nil
}

// effectiveMaxFrame clamps a peer limit to the absolute frame cap.
func effectiveMaxFrame(limit uint32) uint32 {
	if limit == 0 || limit > MaxFrame {
		return MaxFrame
	}
	return limit
}

// writeFull writes all of b, handling short writes from the underlying stream.
func writeFull(w io.Writer, b []byte) error {
	for len(b) > 0 {
		n, err := w.Write(b)
		if n > 0 {
			b = b[n:]
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}
