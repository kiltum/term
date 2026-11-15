package themes

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// normalizeColor validates a color and returns it as lowercase "#rrggbb".
// Supported inputs are "#rgb", "#rrggbb", "rgb:r/g/b" (1 to 4 hex digits per
// component) and the same forms wrapped in single or double quotes. Alpha
// colors are rejected because Theme has no alpha channel.
func normalizeColor(raw, key string) (string, error) {
	s := strings.TrimSpace(raw)
	s = unquote(s)
	if s == "" {
		return "", fmt.Errorf("%s: empty color", key)
	}

	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "#") {
		return normalizeHexColor(lower[1:], key, raw)
	}
	if strings.HasPrefix(lower, "rgb:") {
		return normalizeRGBColor(lower[4:], key, raw)
	}
	return "", fmt.Errorf("%s: invalid color %q (want #rgb, #rrggbb or rgb:r/g/b)", key, raw)
}

func normalizeHexColor(h, key, raw string) (string, error) {
	switch len(h) {
	case 3:
		for i := 0; i < len(h); i++ {
			if !isHex(h[i]) {
				return "", fmt.Errorf("%s: invalid color %q", key, raw)
			}
		}
		return "#" + string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]}), nil
	case 4, 8:
		return "", fmt.Errorf("%s: alpha colors are not supported: %q", key, raw)
	case 6:
		for i := 0; i < len(h); i++ {
			if !isHex(h[i]) {
				return "", fmt.Errorf("%s: invalid color %q", key, raw)
			}
		}
		return "#" + h, nil
	default:
		return "", fmt.Errorf("%s: invalid color %q (want #rgb or #rrggbb)", key, raw)
	}
}

func normalizeRGBColor(components, key, raw string) (string, error) {
	parts := strings.Split(components, "/")
	if len(parts) != 3 {
		return "", fmt.Errorf("%s: invalid color %q (want rgb:r/g/b)", key, raw)
	}
	var out [3]byte
	for i, part := range parts {
		if len(part) < 1 || len(part) > 4 {
			return "", fmt.Errorf("%s: invalid color %q (rgb components are 1 to 4 hex digits)", key, raw)
		}
		v, err := strconv.ParseUint(part, 16, 16)
		if err != nil {
			return "", fmt.Errorf("%s: invalid color %q", key, raw)
		}
		maxValue := uint64(1)<<(4*len(part)) - 1
		out[i] = byte((v*255 + maxValue/2) / maxValue)
	}
	return fmt.Sprintf("#%02x%02x%02x", out[0], out[1], out[2]), nil
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// unquote removes one layer of matching single or double quotes.
func unquote(s string) string {
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

// rgbHex converts three 0..1 components to "#rrggbb".
func rgbHex(r, g, b float64, key string) (string, error) {
	var c [3]byte
	for i, v := range []float64{r, g, b} {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
			return "", fmt.Errorf("%s: color component %g is outside 0..1", key, v)
		}
		c[i] = byte(v*255 + 0.5)
	}
	return fmt.Sprintf("#%02x%02x%02x", c[0], c[1], c[2]), nil
}
