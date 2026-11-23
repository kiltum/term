package protocol

import (
	"bytes"
	"strings"
	"testing"

	"github.com/kiltum/term/vt"
)

// TestDecodeFileAckRequiresSHA256 pins the fixed-length hash field: a peer that
// sends a truncated or padded hash must be rejected, not silently interning a
// wrong digest.
func TestDecodeFileAckRequiresSHA256(t *testing.T) {
	enc := &encBuf{}
	enc.u64(1)
	enc.u64(0)
	enc.boolean(true)
	if err := enc.bytes([]byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	enc.name("")
	if _, err := DecodeFileAck(enc.b); err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Fatalf("short sha256 error = %v", err)
	}

	valid := &encBuf{}
	valid.u64(1)
	valid.u64(0)
	valid.boolean(true)
	if err := valid.bytes(make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	valid.name("")
	ack, err := DecodeFileAck(valid.b)
	if err != nil {
		t.Fatalf("valid FILE_ACK: %v", err)
	}
	if !ack.Done || ack.SHA256 != [32]byte{} {
		t.Fatalf("ack = %+v", ack)
	}
}

// TestListDecodersBoundCountsByRemainingBytes exercises the pre-allocation
// bound: a count that cannot possibly fit in the payload is rejected before a
// slice is sized for it. The distinctive error is what the old decoder lacked.
func TestListDecodersBoundCountsByRemainingBytes(t *testing.T) {
	const want = "exceeds remaining bytes"

	t.Run("topology children", func(t *testing.T) {
		enc := &encBuf{}
		enc.u64(7) // session id
		enc.u16(1) // one tab
		enc.u64(1) // tab id
		enc.u8(topologySplit)
		enc.u64(1)                // node id
		enc.u8(uint8(SplitRight)) // direction
		enc.u16(5000)             // ratio
		enc.u16(MaxTopologyNodes) // children, none encoded
		enc.u64(0)                // active pane
		enc.u64(1)                // active tab
		_, err := DecodeTopology(enc.b)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("topology error = %v", err)
		}
	})

	t.Run("session meta", func(t *testing.T) {
		enc := &encBuf{}
		enc.u16(MaxSessions)
		if _, err := DecodeSessionMetaList(enc.b); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("session meta error = %v", err)
		}
	})

	t.Run("session program", func(t *testing.T) {
		enc := &encBuf{}
		enc.u16(MaxSessions)
		if _, err := DecodeSessionProgramList(enc.b); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("session program error = %v", err)
		}
	})

	t.Run("program records", func(t *testing.T) {
		enc := &encBuf{}
		enc.u64(1)
		enc.u64(1)
		enc.u16(MaxProgramRecords)
		if _, err := DecodePaneProgram(enc.b); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("program records error = %v", err)
		}
	})

	t.Run("hello features", func(t *testing.T) {
		enc := &encBuf{}
		enc.b = append(enc.b, Magic...)
		enc.u16(MajorVersion)
		enc.u16(MinorVersion)
		enc.u16(MaxFeatures)
		if _, err := DecodeHello(enc.b); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("hello features error = %v", err)
		}
	})

	t.Run("hello sessions", func(t *testing.T) {
		enc := &encBuf{}
		enc.u16(MajorVersion)
		enc.u16(MinorVersion)
		if err := enc.features(nil); err != nil {
			t.Fatal(err)
		}
		enc.limits(DefaultLimits())
		if err := enc.name("core"); err != nil {
			t.Fatal(err)
		}
		enc.u64(1)
		enc.u16(MaxSessions)
		if _, err := DecodeHelloOK(enc.b); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("hello sessions error = %v", err)
		}
	})
}

// TestWriterEnforcesPeerPayloadLimits pins the sender-side caps: a message that
// encodes more than the peer advertised is rejected before framing.
func TestWriterEnforcesPeerPayloadLimits(t *testing.T) {
	t.Run("snapshot bytes", func(t *testing.T) {
		var buf bytes.Buffer
		w := NewWriter(&buf, Limits{MaxFrame: MaxFrame, MaxSnapshotBytes: 32})
		snap := &PaneFull{Snapshot: PaneSnapshot{
			State: PaneState{Cols: 4, Rows: 1},
			Rows:  []CellRow{{Index: 0, Cells: []vt.Cell{{Rune: 'a', Width: 1}}}},
		}}
		if err := w.WriteMessage(snap); err == nil || !strings.Contains(err.Error(), "peer limit") {
			t.Fatalf("snapshot error = %v", err)
		}
		if buf.Len() != 0 {
			t.Fatalf("rejected snapshot wrote %d bytes", buf.Len())
		}
	})

	t.Run("image bytes", func(t *testing.T) {
		var buf bytes.Buffer
		w := NewWriter(&buf, Limits{MaxFrame: MaxFrame, MaxImageBytes: 16})
		ev := &Event{Event: PaneEvent{Kind: EventImage, Image: &ImagePayload{
			Action: vt.ImagePut, Format: "png", Data: make([]byte, 64),
		}}}
		if err := w.WriteMessage(ev); err == nil || !strings.Contains(err.Error(), "peer limit") {
			t.Fatalf("image error = %v", err)
		}
		if buf.Len() != 0 {
			t.Fatalf("rejected image wrote %d bytes", buf.Len())
		}
	})

	t.Run("within limits", func(t *testing.T) {
		var buf bytes.Buffer
		w := NewWriter(&buf, DefaultLimits())
		if err := w.WriteMessage(&PaneFull{Snapshot: PaneSnapshot{
			State: PaneState{Cols: 1, Rows: 1},
			Rows:  []CellRow{{Index: 0, Cells: []vt.Cell{{Rune: 'a', Width: 1}}}},
		}}); err != nil {
			t.Fatalf("small snapshot rejected: %v", err)
		}
	})
}
