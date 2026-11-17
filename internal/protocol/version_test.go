package protocol

import (
	"errors"
	"reflect"
	"testing"
)

func TestNegotiateClientNewer(t *testing.T) {
	got, err := Negotiate(
		Advertisement{Major: 1, Minor: 5, Features: []Feature{{Name: FeatureFileTransfer, Version: 1}}},
		Advertisement{Major: 1, Minor: 0},
	)
	if err != nil {
		t.Fatalf("Negotiate: %v", err)
	}
	if got.Major != 1 || got.Minor != 0 {
		t.Fatalf("version = %d.%d, want 1.0", got.Major, got.Minor)
	}
	if len(got.Features) != 0 {
		t.Fatalf("features = %v, want none", got.Features)
	}
}

func TestNegotiateClientOlder(t *testing.T) {
	got, err := Negotiate(
		Advertisement{Major: 1, Minor: 0},
		Advertisement{Major: 1, Minor: 5, Features: []Feature{{Name: FeatureFileTransfer, Version: 1}}},
	)
	if err != nil {
		t.Fatalf("Negotiate: %v", err)
	}
	if got.Major != 1 || got.Minor != 0 {
		t.Fatalf("version = %d.%d, want 1.0", got.Major, got.Minor)
	}
	if got.Has(FeatureFileTransfer) {
		t.Fatal("file-transfer negotiated although the client did not advertise it")
	}
}

func TestNegotiateFeatureVersionMin(t *testing.T) {
	got, err := Negotiate(
		Advertisement{Major: 1, Minor: 5, Features: []Feature{{Name: FeatureFileTransfer, Version: 1}}},
		Advertisement{Major: 1, Minor: 2, Features: []Feature{{Name: FeatureFileTransfer, Version: 3}}},
	)
	if err != nil {
		t.Fatalf("Negotiate: %v", err)
	}
	version, ok := got.FeatureVersion(FeatureFileTransfer)
	if !ok {
		t.Fatal("file-transfer not negotiated")
	}
	if version != 1 {
		t.Fatalf("feature version = %d, want 1", version)
	}
}

func TestNegotiateMajorMismatch(t *testing.T) {
	_, err := Negotiate(
		Advertisement{Major: 2, Minor: 0},
		Advertisement{Major: 1, Minor: 5},
	)
	if !errors.Is(err, ErrMajorMismatch) {
		t.Fatalf("error = %v, want ErrMajorMismatch", err)
	}
}

func TestNegotiateUnknownFeaturesIgnored(t *testing.T) {
	got, err := Negotiate(
		Advertisement{Major: 1, Minor: 1, Features: []Feature{
			{Name: FeatureObserverClient, Version: 1},
			{Name: "x-unknown", Version: 9},
		}},
		Advertisement{Major: 1, Minor: 1, Features: []Feature{
			{Name: FeatureFileTransfer, Version: 1},
			{Name: "y-unknown", Version: 2},
		}},
	)
	if err != nil {
		t.Fatalf("Negotiate: %v", err)
	}
	if len(got.Features) != 0 {
		t.Fatalf("features = %v, want none", got.Features)
	}
}

func TestNegotiateBackportedFeature(t *testing.T) {
	got, err := Negotiate(
		Advertisement{Major: 1, Minor: 5, Features: []Feature{{Name: FeatureFileTransfer, Version: 1}}},
		Advertisement{Major: 1, Minor: 3, Features: []Feature{{Name: FeatureFileTransfer, Version: 1}}},
	)
	if err != nil {
		t.Fatalf("Negotiate: %v", err)
	}
	if !got.Has(FeatureFileTransfer) {
		t.Fatal("backported feature should be negotiated by name, not minor")
	}
	if got.Has(FeatureAgentStatus) {
		t.Fatal("unadvertised feature reported as negotiated")
	}
}

func TestNegotiateDuplicateFeatureTakesLowest(t *testing.T) {
	got, err := Negotiate(
		Advertisement{Major: 1, Minor: 1, Features: []Feature{
			{Name: FeatureFileTransfer, Version: 3},
			{Name: FeatureFileTransfer, Version: 1},
		}},
		Advertisement{Major: 1, Minor: 1, Features: []Feature{{Name: FeatureFileTransfer, Version: 2}}},
	)
	if err != nil {
		t.Fatalf("Negotiate: %v", err)
	}
	version, ok := got.FeatureVersion(FeatureFileTransfer)
	if !ok || version != 1 {
		t.Fatalf("feature = %d (present %v), want 1", version, ok)
	}
}

func TestNegotiateSortsFeatures(t *testing.T) {
	got, err := Negotiate(
		Advertisement{Major: 1, Minor: 1, Features: []Feature{
			{Name: FeatureObserverClient, Version: 1},
			{Name: FeatureFileTransfer, Version: 1},
		}},
		Advertisement{Major: 1, Minor: 1, Features: []Feature{
			{Name: FeatureObserverClient, Version: 1},
			{Name: FeatureFileTransfer, Version: 1},
		}},
	)
	if err != nil {
		t.Fatalf("Negotiate: %v", err)
	}
	want := []Feature{
		{Name: FeatureFileTransfer, Version: 1},
		{Name: FeatureObserverClient, Version: 1},
	}
	if !reflect.DeepEqual(got.Features, want) {
		t.Fatalf("features = %v, want %v", got.Features, want)
	}
}

func TestHandshakeAdvertisements(t *testing.T) {
	hello := &Hello{Major: 1, Minor: 2, Features: []Feature{{Name: FeatureFileTransfer, Version: 1}}}
	if got := hello.Advertisement(); !reflect.DeepEqual(got, Advertisement{
		Major:    1,
		Minor:    2,
		Features: hello.Features,
	}) {
		t.Fatalf("HELLO advertisement = %v", got)
	}

	helloOK := &HelloOK{Major: 1, Minor: 3, Features: []Feature{{Name: FeatureAgentStatus, Version: 1}}}
	if got := helloOK.Advertisement(); !reflect.DeepEqual(got, Advertisement{
		Major:    1,
		Minor:    3,
		Features: helloOK.Features,
	}) {
		t.Fatalf("HELLO_OK advertisement = %v", got)
	}
}

func TestDefaultLimits(t *testing.T) {
	limits := DefaultLimits()
	if limits.MaxFrame != MaxFrame {
		t.Fatalf("MaxFrame = %d, want %d", limits.MaxFrame, MaxFrame)
	}
	if limits.MaxRowsPerFrame == 0 || limits.MaxSnapshotBytes == 0 || limits.MaxImageBytes == 0 {
		t.Fatalf("default limits have a zero bound: %+v", limits)
	}
	if limits.ImageFormats != 0 {
		t.Fatalf("ImageFormats = %d, want baseline zero", limits.ImageFormats)
	}
}
