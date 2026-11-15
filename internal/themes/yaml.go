package themes

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

type yamlFrame struct {
	indent int
	key    string
}

// parseYAML reads the small mapping-only YAML shape used by theme collections:
//
//	name: Apprentice Default
//	accent: "#5f875f"
//	cursor: "#5f875f"
//	background: "#262626"
//	foreground: "#bcbcbc"
//	terminal_colors:
//	  normal:
//	    black: "#1c1c1c"
//	  bright:
//	    red: "#ff8700"
//
// It deliberately does not parse sequences, anchors or multi-document YAML.
// Unknown mapping keys are ignored; unsupported syntax is reported as an
// error rather than guessed at.
func parseYAML(data []byte, name string) (Theme, error) {
	b := newBuilder(name)
	text := string(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}))
	lines := strings.Split(text, "\n")
	var frames []yamlFrame
	var accent string
	selectionSet := false
	found := false

	for lineNo, rawLine := range lines {
		line := strings.TrimSuffix(rawLine, "\r")
		trimmed := strings.TrimLeft(line, " \t")
		if strings.TrimSpace(trimmed) == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indentText := line[:len(line)-len(trimmed)]
		if strings.ContainsRune(indentText, '\t') {
			return Theme{}, fmt.Errorf("yaml line %d: tabs are not allowed for indentation", lineNo+1)
		}
		indent := len(indentText)

		content := strings.TrimSpace(stripYAMLComment(trimmed))
		if content == "" || content == "---" || content == "..." {
			continue
		}
		key, value, ok := splitYAMLMapping(content)
		if !ok {
			return Theme{}, fmt.Errorf("yaml line %d: expected key: value, got %q", lineNo+1, content)
		}

		for len(frames) > 0 && indent <= frames[len(frames)-1].indent {
			frames = frames[:len(frames)-1]
		}
		fullKey := key
		if len(frames) > 0 {
			parts := make([]string, 0, len(frames)+1)
			for _, frame := range frames {
				parts = append(parts, frame.key)
			}
			parts = append(parts, key)
			fullKey = strings.Join(parts, ".")
		}

		if value == "" {
			frames = append(frames, yamlFrame{indent: indent, key: key})
			continue
		}
		scalar, err := yamlScalar(value)
		if err != nil {
			return Theme{}, fmt.Errorf("yaml line %d: %w", lineNo+1, err)
		}

		switch fullKey {
		case "name":
			b.setName(scalar)
		case "foreground":
			found = true
			err = b.setColor(&b.theme.Foreground, fullKey, scalar)
		case "background":
			found = true
			err = b.setColor(&b.theme.Background, fullKey, scalar)
		case "cursor":
			found = true
			err = b.setColor(&b.theme.Cursor, fullKey, scalar)
		case "selection", "selection_background", "selection-background":
			found = true
			err = b.setColor(&b.theme.Selection, fullKey, scalar)
			selectionSet = err == nil
		case "accent":
			found = true
			err = b.setColor(&accent, fullKey, scalar)
		default:
			index, ok := yamlPaletteIndex(fullKey)
			if ok {
				found = true
				err = b.setPalette(index, fullKey, scalar)
			}
		}
		if err != nil {
			return Theme{}, fmt.Errorf("yaml line %d: %w", lineNo+1, err)
		}
	}
	if !found {
		return Theme{}, fmt.Errorf("no YAML theme color keys found")
	}

	// YAML theme collections generally carry an accent but no explicit
	// selection color; use the accent as the selection background.
	if !selectionSet && accent != "" {
		b.theme.Selection = accent
	}
	return b.theme, nil
}

// yamlPaletteIndex recognizes terminal_colors.normal.red and friends.
func yamlPaletteIndex(key string) (int, bool) {
	var offset int
	rest := ""
	switch {
	case strings.HasPrefix(key, "terminal_colors.normal."):
		offset = 0
		rest = strings.TrimPrefix(key, "terminal_colors.normal.")
	case strings.HasPrefix(key, "terminal_colors.bright."):
		offset = 8
		rest = strings.TrimPrefix(key, "terminal_colors.bright.")
	default:
		return 0, false
	}
	names := []string{"black", "red", "green", "yellow", "blue", "magenta", "cyan", "white"}
	for i, name := range names {
		if rest == name {
			return offset + i, true
		}
	}
	return 0, false
}

// splitYAMLMapping splits "key: value" at the first colon outside quotes.
func splitYAMLMapping(s string) (key, value string, ok bool) {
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
		case c == ':':
			return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+1:]), true
		}
	}
	return "", "", false
}

// stripYAMLComment removes a trailing comment that is outside quotes.
func stripYAMLComment(s string) string {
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
			return s[:i]
		}
	}
	return s
}

// yamlScalar resolves quoting for a scalar value.
func yamlScalar(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	switch s[0] {
	case '"':
		if len(s) < 2 || s[len(s)-1] != '"' {
			return "", fmt.Errorf("unterminated double-quoted string")
		}
		v, err := strconv.Unquote(s)
		if err != nil {
			return "", fmt.Errorf("invalid double-quoted string: %w", err)
		}
		return v, nil
	case '\'':
		if len(s) < 2 || s[len(s)-1] != '\'' {
			return "", fmt.Errorf("unterminated single-quoted string")
		}
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'"), nil
	case '[', '{', '&', '*', '|', '>', '!':
		return "", fmt.Errorf("unsupported YAML value %q", s)
	}
	if !utf8.ValidString(s) {
		return "", fmt.Errorf("invalid UTF-8 value")
	}
	return s, nil
}
