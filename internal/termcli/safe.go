package termcli

import (
	"strings"
	"unicode"

	"github.com/kiltum/term/internal/policy"
)

// safeText sanitizes one display field and shortens it. The truncation check
// uses the sanitized text, not the raw input: stripping bidi and control runes
// can leave fewer runes than maxRunes, and slicing the raw length would panic.
func safeText(s string, maxRunes int) string {
	if maxRunes < 1 {
		maxRunes = 1
	}
	raw := strings.TrimSpace(s)
	clean := strings.TrimSpace(policy.SanitizeText(raw, maxRunes+1))
	if clean == "" {
		return "-"
	}
	runes := []rune(clean)
	if len(runes) > maxRunes {
		if maxRunes == 1 {
			return "…"
		}
		runes = append(runes[:maxRunes-1:maxRunes-1], '…')
	}
	return string(runes)
}

// captureText renders captured terminal text for a human terminal: newlines and
// tabs are kept so layout survives, but escape/C1 controls and bidi formatting
// are removed. The raw screen text remains available with --raw and in JSON.
func captureText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case unicode.IsControl(r):
			continue
		case isBidiRune(r):
			continue
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isBidiRune(r rune) bool {
	switch r {
	case 0x061c, 0x200e, 0x200f, 0x202a, 0x202b, 0x202c, 0x202d, 0x202e,
		0x2066, 0x2067, 0x2068, 0x2069:
		return true
	}
	return false
}
