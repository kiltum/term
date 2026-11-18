package protocol

import (
	"errors"
	"testing"

	"github.com/kiltum/term/vt"
)

func ptr[T any](v T) *T { return &v }

func sampleSessionPreview() SessionPreview {
	return SessionPreview{
		PaneID:   12,
		Cols:     6,
		Rows:     3,
		Clusters: map[uint32]string{4: "é"},
		Lines: []CellRow{
			{Index: 0, Cells: []vt.Cell{{Rune: 'o', Width: 1}, {Rune: 'k', Width: 1}, {Rune: 'é', Width: 1, Cluster: 4}}},
			{Index: 1, Cells: []vt.Cell{{Rune: '>', Width: 1}, {Rune: ' ', Width: 1}}},
			{Index: 2, Cells: []vt.Cell{{Rune: '.', Width: 1}}},
		},
	}
}

func TestSessionMetaValidation(t *testing.T) {
	if _, err := (&ListSessionMeta{Cols: MaxPreviewCols + 1}).Encode(); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("oversized preview encode error = %v", err)
	}
	if _, err := DecodeListSessionMeta([]byte{MaxPreviewCols + 1, 0, 1, 0}); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("oversized preview decode error = %v", err)
	}
	if _, err := (&RenameSession{Name: ""}).Encode(); err != nil {
		t.Fatalf("empty rename encode: %v", err)
	}
	if _, err := DecodeRenameSession([]byte{1}); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("short rename decode error = %v", err)
	}
	bad := sampleSessionPreview()
	bad.Lines[0].Index = 3
	if _, err := (&SessionMetaList{Sessions: []SessionMeta{{
		Summary: SessionSummary{ID: 1}, Preview: &bad,
	}}}).Encode(); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("bad preview row index encode error = %v", err)
	}
}

// TestSessionMetaListCoreGenerationRoundTrip pins the session-metadata v2
// trailing field: it decodes when present, reads as zero for an exact v1
// payload, and a v1 layout never carries trailing bytes.
func TestSessionMetaListCoreGenerationRoundTrip(t *testing.T) {
	m := &SessionMetaList{Sessions: []SessionMeta{{Title: "t"}}, CoreGeneration: 0xdeadbeefcafe}
	payload, err := m.Encode()
	if err != nil {
		t.Fatal(err)
	}
	back, err := DecodeSessionMetaList(payload)
	if err != nil {
		t.Fatal(err)
	}
	if back.CoreGeneration != 0xdeadbeefcafe {
		t.Fatalf("generation = %#x, want %#x", back.CoreGeneration, uint64(0xdeadbeefcafe))
	}

	// A zero generation encodes the exact v1 layout.
	v1 := &SessionMetaList{Sessions: m.Sessions}
	payload, err = v1.Encode()
	if err != nil {
		t.Fatal(err)
	}
	back, err = DecodeSessionMetaList(payload)
	if err != nil {
		t.Fatal(err)
	}
	if back.CoreGeneration != 0 {
		t.Fatalf("v1 payload decoded generation = %#x, want 0", back.CoreGeneration)
	}
}
