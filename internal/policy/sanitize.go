package policy

import (
	"strings"
	"unicode"
)

// DefaultMaxRunes bounds sanitized notification and title text. It matches the
// vt core's oscMaxTitleRunes.
const DefaultMaxRunes = 1024

// SanitizeText removes characters that must never reach display text:
//
//   - C0, DEL and C1 controls (unicode.IsControl), so ESC, BEL, newlines and
//     other escape or line-breaking bytes cannot be smuggled into a dialog,
//     notification or title;
//   - bidirectional controls (LRM, RLM, ALM, LRE/RLE/PDF/LRO/RLO and the
//     isolate controls), which can make displayed text order differ from the
//     bytes the user is trusting.
//
// Valid UTF-8 is preserved, including emoji and combining marks. Invalid UTF-8
// bytes decode to U+FFFD. The result is capped at maxRunes runes; maxRunes <= 0
// uses DefaultMaxRunes.
func SanitizeText(s string, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = DefaultMaxRunes
	}
	var b strings.Builder
	hint := len(s)
	if hint > maxRunes*4 {
		hint = maxRunes * 4
	}
	b.Grow(hint)

	n := 0
	for _, r := range s {
		if isUnsafeDisplayRune(r) {
			continue
		}
		if n >= maxRunes {
			break
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

// isUnsafeDisplayRune reports whether r must be stripped from display text.
func isUnsafeDisplayRune(r rune) bool {
	if unicode.IsControl(r) {
		return true
	}
	switch r {
	case 0x061c, // ARABIC LETTER MARK
		0x200e, // LEFT-TO-RIGHT MARK
		0x200f, // RIGHT-TO-LEFT MARK
		0x202a, // LEFT-TO-RIGHT EMBEDDING
		0x202b, // RIGHT-TO-LEFT EMBEDDING
		0x202c, // POP DIRECTIONAL FORMATTING
		0x202d, // LEFT-TO-RIGHT OVERRIDE
		0x202e, // RIGHT-TO-LEFT OVERRIDE
		0x2066, // LEFT-TO-RIGHT ISOLATE
		0x2067, // RIGHT-TO-LEFT ISOLATE
		0x2068, // FIRST STRONG ISOLATE
		0x2069: // POP DIRECTIONAL ISOLATE
		return true
	}
	return false
}
