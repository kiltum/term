package themes

import (
	"fmt"
	"strconv"
	"strings"
)

// parseKitty reads a kitty .conf or extensionless theme file:
//
//	background = #262626
//	foreground = "#bcbcbc"
//	palette = 3=#87875f
//	color0 = #1c1c1c
//
// Unknown keys are ignored.
func parseKitty(data []byte, name string) (Theme, error) {
	b := newBuilder(name)
	found := false
	lines := strings.Split(string(data), "\n")
	for lineNo, line := range lines {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			// Kitty directives without a value are not colors; ignore them.
			continue
		}
		key := strings.TrimSpace(line[:eq])
		value := strings.TrimSpace(line[eq+1:])
		value = stripInlineComment(value)
		value = unquote(strings.TrimSpace(value))
		lowerKey := strings.ToLower(key)

		var err error
		switch {
		case lowerKey == "background":
			found = true
			err = b.setColor(&b.theme.Background, key, value)
		case lowerKey == "foreground":
			found = true
			err = b.setColor(&b.theme.Foreground, key, value)
		case lowerKey == "cursor", lowerKey == "cursor-color", lowerKey == "cursor_color":
			found = true
			err = b.setColor(&b.theme.Cursor, key, value)
		case lowerKey == "selection-background", lowerKey == "selection_background", lowerKey == "selection-bg":
			found = true
			err = b.setColor(&b.theme.Selection, key, value)
		case strings.HasPrefix(lowerKey, "color"):
			index, convErr := strconv.Atoi(lowerKey[len("color"):])
			if convErr != nil {
				// Not a palette slot (for example "color_scheme"); ignore.
				continue
			}
			if index >= 0 && index <= 15 {
				found = true
				err = b.setPalette(index, key, value)
			}
		case lowerKey == "palette":
			index, color, ok := splitPaletteEntry(value)
			if !ok {
				return Theme{}, fmt.Errorf("line %d: palette: expected N=#rrggbb, got %q", lineNo+1, value)
			}
			if index >= 0 && index <= 15 {
				found = true
				err = b.setPalette(index, fmt.Sprintf("palette %d", index), color)
			}
		}
		if err != nil {
			return Theme{}, fmt.Errorf("line %d: %w", lineNo+1, err)
		}
	}
	if !found {
		return Theme{}, fmt.Errorf("no kitty theme color keys found")
	}
	return b.theme, nil
}

// splitPaletteEntry parses the value of a kitty "palette" directive.
func splitPaletteEntry(value string) (int, string, bool) {
	idx, color, ok := strings.Cut(value, "=")
	if !ok {
		return 0, "", false
	}
	index, err := strconv.Atoi(strings.TrimSpace(idx))
	if err != nil {
		return 0, "", false
	}
	return index, unquote(strings.TrimSpace(color)), true
}

// stripInlineComment removes a trailing "#" comment that is outside quotes.
// A value that itself starts with "#" is a color, not a comment.
func stripInlineComment(s string) string {
	if s == "" || strings.HasPrefix(s, "#") {
		return s
	}
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == '\\' && quote == '"' {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '#' && (i == 0 || s[i-1] == ' ' || s[i-1] == '\t'):
			return strings.TrimSpace(s[:i])
		}
	}
	return s
}
