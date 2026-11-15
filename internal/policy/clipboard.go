package policy

import (
	"encoding/base64"
	"errors"
	"fmt"
)

// MaxClipboardEncodedLen is the largest base64 payload that can fit within the
// core's encoded OSC 52 cap (MaxClipboardEncodedBytes). It bounds work before a
// decode is attempted. Padded and unpadded base64 both fit under this length.
const MaxClipboardEncodedLen = MaxClipboardEncodedBytes

// Errors reported by DecodeClipboard. Callers may test them with errors.Is to
// distinguish a policy rejection from an ordinary decode failure.
var (
	// ErrClipboardTooLarge means the encoded or decoded payload exceeds the
	// clipboard cap and must not be written.
	ErrClipboardTooLarge = errors.New("policy: clipboard payload too large")
	// ErrInvalidBase64 means the OSC 52 payload was not valid base64.
	ErrInvalidBase64 = errors.New("policy: invalid base64 clipboard payload")
)

// DecodeClipboard decodes the base64 payload carried by an OSC 52 write event
// (vt.EventClipboard.Data) into the text that should be placed on the
// clipboard.
//
// An empty payload is valid and represents a clipboard clear. Both padded and
// unpadded standard base64 are accepted. The encoded size is capped at
// MaxClipboardEncodedLen, matching the vt core, and the decoded size at
// MaxClipboardBytes. The decoded check cannot trigger when the encoded cap
// holds for well-formed base64; it remains as defense in depth for direct
// callers. The returned bytes are not sanitized: clipboard content is data, not
// display text.
func DecodeClipboard(data string) (string, error) {
	if data == "" {
		return "", nil
	}
	if len(data) > MaxClipboardEncodedLen {
		return "", fmt.Errorf("%w: %d encoded bytes", ErrClipboardTooLarge, len(data))
	}
	decoded, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		decoded, err = base64.RawStdEncoding.DecodeString(data)
	}
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidBase64, err)
	}
	if len(decoded) > MaxClipboardBytes {
		return "", fmt.Errorf("%w: %d decoded bytes", ErrClipboardTooLarge, len(decoded))
	}
	return string(decoded), nil
}
