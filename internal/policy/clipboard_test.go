package policy

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func TestDecodeClipboard(t *testing.T) {
	text := "hello — 世界\nline two"
	encoded := base64.StdEncoding.EncodeToString([]byte(text))
	got, err := DecodeClipboard(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if got != text {
		t.Fatalf("DecodeClipboard = %q, want %q", got, text)
	}
}

func TestDecodeClipboardEmpty(t *testing.T) {
	got, err := DecodeClipboard("")
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Fatalf("DecodeClipboard(\"\") = %q", got)
	}
}

func TestDecodeClipboardRawBase64(t *testing.T) {
	// Unpadded standard base64 ("hello" has no padding, use 5 bytes -> 8 chars).
	raw := base64.RawStdEncoding.EncodeToString([]byte("abcde"))
	got, err := DecodeClipboard(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got != "abcde" {
		t.Fatalf("DecodeClipboard = %q", got)
	}
}

func TestDecodeClipboardInvalid(t *testing.T) {
	if _, err := DecodeClipboard("!!!!"); !errors.Is(err, ErrInvalidBase64) {
		t.Fatalf("err = %v, want ErrInvalidBase64", err)
	}
}

func TestDecodeClipboardEncodedTooLarge(t *testing.T) {
	data := strings.Repeat("A", MaxClipboardEncodedLen+4)
	if _, err := DecodeClipboard(data); !errors.Is(err, ErrClipboardTooLarge) {
		t.Fatalf("err = %v, want ErrClipboardTooLarge", err)
	}
}

func TestDecodeClipboardCaps(t *testing.T) {
	// The constants mirror vt's cap on the encoded payload: 4/3 expansion
	// means a full encoded payload decodes to three quarters as many bytes.
	if MaxClipboardEncodedLen != MaxClipboardEncodedBytes {
		t.Fatalf("MaxClipboardEncodedLen = %d, want MaxClipboardEncodedBytes %d", MaxClipboardEncodedLen, MaxClipboardEncodedBytes)
	}
	if MaxClipboardBytes != MaxClipboardEncodedBytes/4*3 {
		t.Fatalf("MaxClipboardBytes = %d, want %d", MaxClipboardBytes, MaxClipboardEncodedBytes/4*3)
	}

	// The largest accepted decoded payload encodes to exactly the encoded cap.
	data := base64.StdEncoding.EncodeToString(make([]byte, MaxClipboardBytes))
	if len(data) != MaxClipboardEncodedLen {
		t.Fatalf("encoded length %d != MaxClipboardEncodedLen %d", len(data), MaxClipboardEncodedLen)
	}
	got, err := DecodeClipboard(data)
	if err != nil {
		t.Fatalf("decode at cap: %v", err)
	}
	if len(got) != MaxClipboardBytes {
		t.Fatalf("decoded length = %d, want %d", len(got), MaxClipboardBytes)
	}

	// One byte over the encoded cap is rejected before decoding. With the
	// encoded cap in place a well-formed payload can never exceed the decoded
	// cap, so that post-decode branch is defense in depth only.
	over := strings.Repeat("A", MaxClipboardEncodedLen+1)
	if _, err := DecodeClipboard(over); !errors.Is(err, ErrClipboardTooLarge) {
		t.Fatalf("err = %v, want ErrClipboardTooLarge", err)
	}
}

func TestDecodeClipboardPreservesBytes(t *testing.T) {
	raw := []byte{0x00, 'a', '\n', 0xff, 0xfe}
	got, err := DecodeClipboard(base64.StdEncoding.EncodeToString(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got != string(raw) {
		t.Fatalf("DecodeClipboard = %q, want %q", got, string(raw))
	}
}
