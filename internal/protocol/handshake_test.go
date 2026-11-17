package protocol

import (
	"encoding/binary"
	"errors"
	"reflect"
	"testing"
)

// helloPayload builds a syntactically complete HELLO payload so tests can vary
// one field without going through Hello.Encode's validation.
func helloPayload(mode byte, name []byte) []byte {
	enc := &encBuf{}
	enc.b = append(enc.b, Magic...)
	enc.u16(1)
	enc.u16(0)
	enc.u16(0) // no features
	enc.limits(DefaultLimits())
	enc.u64(7)
	enc.u8(mode)
	enc.grid(GridSize{Cols: 80, Rows: 24})
	enc.cell(CellSize{W: 8, H: 16})
	enc.u8(0) // no query baseline
	enc.u32(uint32(len(name)))
	enc.b = append(enc.b, name...)
	return enc.b
}

func TestHelloRoundTrip(t *testing.T) {
	baseline := &QueryBaseline{
		Foreground:  RGB{R: 1, G: 2, B: 3},
		Background:  RGB{R: 4, G: 5, B: 6},
		Cursor:      RGB{R: 7, G: 8, B: 9},
		CursorStyle: 2,
		CursorBlink: true,
	}
	baseline.Palette[0] = RGB{R: 10, G: 11, B: 12}
	baseline.Palette[255] = RGB{R: 13, G: 14, B: 15}

	want := &Hello{
		Major: 1,
		Minor: 5,
		Features: []Feature{
			{Name: FeatureObserverClient, Version: 1},
			{Name: FeatureFileTransfer, Version: 2},
		},
		Limits:        Limits{MaxFrame: 1 << 20, MaxRowsPerFrame: 32, MaxSnapshotBytes: 1 << 24, MaxImageBytes: 1 << 20, ImageFormats: 3},
		ClientID:      99,
		AttachMode:    AttachObserver,
		Grid:          GridSize{Cols: 120, Rows: 40},
		CellPx:        CellSize{W: 9, H: 18},
		QueryBaseline: baseline,
		ClientName:    "test-client",
	}

	payload, err := want.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	got, err := DecodeHello(payload)
	if err != nil {
		t.Fatalf("DecodeHello: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("decoded HELLO = %+v, want %+v", got, want)
	}
}

func TestHelloWithoutBaselineRoundTrip(t *testing.T) {
	want := &Hello{
		Major:      MajorVersion,
		Minor:      MinorVersion,
		Limits:     DefaultLimits(),
		AttachMode: AttachController,
		Grid:       GridSize{Cols: 80, Rows: 24},
		CellPx:     CellSize{W: 8, H: 16},
		ClientName: "term",
	}
	payload, err := want.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	got, err := DecodeHello(payload)
	if err != nil {
		t.Fatalf("DecodeHello: %v", err)
	}
	if got.QueryBaseline != nil {
		t.Fatalf("QueryBaseline = %+v, want nil", got.QueryBaseline)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("decoded HELLO = %+v, want %+v", got, want)
	}
}

func TestHelloBadMagic(t *testing.T) {
	payload := helloPayload(0, nil)
	payload[0] = 'X'
	if _, err := DecodeHello(payload); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", err)
	}
}

func TestHelloInvalidAttachModeEncode(t *testing.T) {
	hello := &Hello{AttachMode: AttachMode(9)}
	if _, err := hello.Encode(); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", err)
	}
}

func TestHelloInvalidAttachModeDecode(t *testing.T) {
	if _, err := DecodeHello(helloPayload(9, []byte("x"))); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", err)
	}
}

func TestHelloInvalidUTF8Name(t *testing.T) {
	payload := helloPayload(0, []byte{0xff, 0xfe})
	if _, err := DecodeHello(payload); !errors.Is(err, ErrInvalidUTF8) {
		t.Fatalf("error = %v, want ErrInvalidUTF8", err)
	}
}

func TestHelloTrailingBytes(t *testing.T) {
	payload := append(helloPayload(0, nil), 0)
	if _, err := DecodeHello(payload); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", err)
	}
}

func TestHelloFeatureCountBound(t *testing.T) {
	payload := helloPayload(0, nil)
	// Feature count follows the magic, major and minor.
	binary.LittleEndian.PutUint16(payload[12:14], MaxFeatures+1)
	if _, err := DecodeHello(payload); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", err)
	}
}

func TestHelloEmptyFeatureName(t *testing.T) {
	enc := &encBuf{}
	enc.b = append(enc.b, Magic...)
	enc.u16(1)
	enc.u16(0)
	enc.u16(1) // one feature
	enc.u32(0) // empty name
	enc.u16(1) // version
	enc.limits(DefaultLimits())
	enc.u64(0)
	enc.u8(0)
	enc.grid(GridSize{Cols: 80, Rows: 24})
	enc.cell(CellSize{W: 8, H: 16})
	enc.u8(0)
	enc.u32(0)
	if _, err := DecodeHello(enc.b); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", err)
	}
}

func TestHelloEncodeFeatureBounds(t *testing.T) {
	hello := &Hello{Features: make([]Feature, MaxFeatures+1)}
	if _, err := hello.Encode(); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", err)
	}
}

func TestHelloOKRoundTrip(t *testing.T) {
	want := &HelloOK{
		Major:       1,
		Minor:       5,
		Features:    []Feature{{Name: FeatureAgentStatus, Version: 1}},
		Limits:      DefaultLimits(),
		CoreVersion: "term-core 1.5",
		ClientID:    1234,
		Sessions: []SessionSummary{
			{ID: 1, Name: "default", Tabs: 2, Panes: 3, Controllers: 1},
			{ID: 2, Name: "work", Tabs: 1, Panes: 1},
		},
	}
	payload, err := want.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	got, err := DecodeHelloOK(payload)
	if err != nil {
		t.Fatalf("DecodeHelloOK: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("decoded HELLO_OK = %+v, want %+v", got, want)
	}
}

func TestHelloOKInvalidUTF8CoreVersion(t *testing.T) {
	want := &HelloOK{Major: 1, Minor: 0, CoreVersion: "term-core", Limits: DefaultLimits()}
	payload, err := want.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	// CoreVersion bytes start after major, minor, feature count, limits and
	// the string's u32 length.
	const versionOffset = 2 + 2 + 2 + 18 + 4
	payload[versionOffset] = 0xff
	if _, err := DecodeHelloOK(payload); !errors.Is(err, ErrInvalidUTF8) {
		t.Fatalf("error = %v, want ErrInvalidUTF8", err)
	}
}

func TestHelloOKSessionCountBound(t *testing.T) {
	hello := &HelloOK{Sessions: make([]SessionSummary, MaxSessions+1)}
	if _, err := hello.Encode(); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", err)
	}
}

func TestQueryBaselinePresenceByte(t *testing.T) {
	payload := helloPayload(0, nil)
	// The presence byte follows magic, version, features, limits, client id,
	// attach mode, grid and cell.
	presence := 8 + 2 + 2 + 2 + 18 + 8 + 1 + 4 + 4
	payload[presence] = 2
	if _, err := DecodeHello(payload); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", err)
	}
}

func TestLimitBlockRoundTrip(t *testing.T) {
	want := Limits{
		MaxFrame:         1234,
		MaxRowsPerFrame:  7,
		MaxSnapshotBytes: 999,
		MaxImageBytes:    555,
		ImageFormats:     0xf0,
	}
	hello := &Hello{Major: 1, Limits: want}
	payload, err := hello.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	got, err := DecodeHello(payload)
	if err != nil {
		t.Fatalf("DecodeHello: %v", err)
	}
	if !reflect.DeepEqual(got.Limits, want) {
		t.Fatalf("limits = %+v, want %+v", got.Limits, want)
	}
}
