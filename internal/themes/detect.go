package themes

import (
	"bytes"
	"fmt"
	"strings"
)

// sniffContent detects a theme format for files whose extension is missing or
// unknown. XML plists are inspected by their top-level keys; table headers,
// YAML mappings and key=value files are recognized structurally.
func sniffContent(data []byte, name string) (Theme, error) {
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
	if len(trimmed) == 0 {
		return Theme{}, fmt.Errorf("empty file")
	}

	if bytes.HasPrefix(trimmed, []byte("<?xml")) ||
		bytes.HasPrefix(trimmed, []byte("<plist")) ||
		bytes.HasPrefix(trimmed, []byte("<dict")) {
		root, err := parseXMLPlist(trimmed)
		if err != nil {
			return Theme{}, fmt.Errorf("xml plist: %w", err)
		}
		if root.kind != plistDict {
			return Theme{}, fmt.Errorf("unsupported XML plist theme: root is not a dictionary")
		}
		if _, ok := root.dict["Background Color"]; ok {
			return parseITermRoot(root, name)
		}
		if _, ok := root.dict["BackgroundColor"]; ok {
			return parseTerminalRoot(root, name)
		}
		if _, ok := root.dict["Ansi 0 Color"]; ok {
			return parseITermRoot(root, name)
		}
		return Theme{}, fmt.Errorf("unsupported XML plist theme: no known color keys")
	}

	if bytes.HasPrefix(trimmed, []byte("bplist00")) {
		return Theme{}, fmt.Errorf("unsupported theme format: bare binary plist (expected an iTerm2 or Terminal plist)")
	}

	if looksLikeTOML(trimmed) {
		return parseGhostty(trimmed, name)
	}
	// Check kitty before YAML: a whitespace directive such as
	// "foreground rgb:ff/00/00" contains a colon that the YAML sniffer would
	// otherwise mistake for a mapping.
	if looksLikeKitty(trimmed) {
		return parseKitty(trimmed, name)
	}
	if looksLikeYAML(trimmed) {
		return parseYAML(trimmed, name)
	}
	if bytes.Contains(trimmed, []byte("=")) {
		return parseKitty(trimmed, name)
	}
	return Theme{}, fmt.Errorf("unsupported theme format")
}

// looksLikeKitty recognizes a kitty theme by its color directives, including
// the whitespace-separated form real kitty configs use ("background #000000")
// that has no "=" to key off.
func looksLikeKitty(data []byte) bool {
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, _, ok := splitKittyDirective(line)
		if !ok {
			continue
		}
		if kittyColorKey(key) {
			return true
		}
	}
	return false
}

func looksLikeTOML(data []byte) bool {
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			return true
		}
		return false
	}
	return false
}

func looksLikeYAML(data []byte) bool {
	sawMapping := false
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || line == "---" || line == "..." {
			continue
		}
		if strings.HasPrefix(line, "-") || strings.Contains(line, "=") {
			return false
		}
		if _, _, ok := splitYAMLMapping(line); !ok {
			return false
		}
		sawMapping = true
	}
	return sawMapping
}
