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

func TestDecodeClipboardDecodedTooLarge(t *testing.T) {
	// This encodes to MaxClipboardEncodedLen exactly but decodes one byte over
	// the cap, exercising the post-decode check.
	data := base64.StdEncoding.EncodeToString(make([]byte, MaxClipboardBytes+1))
	if len(data) > MaxClipboardEncodedLen {
		t.Fatalf("encoded length %d exceeds MaxClipboardEncodedLen %d", len(data), MaxClipboardEncodedLen)
	}
	if _, err := DecodeClipboard(data); !errors.Is(err, ErrClipboardTooLarge) {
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
