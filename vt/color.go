package vt

import (
	"fmt"
	"strconv"
	"strings"
)

// ColorMode describes how a Color is interpreted.
type ColorMode uint8

const (
	// ColorDefault means "use the theme default" (foreground or background).
	ColorDefault ColorMode = iota
	// ColorIndexed is a palette index (0-255).
	ColorIndexed
	// ColorRGB is a 24-bit color.
	ColorRGB
)

// Color is a terminal color: default, palette index, or RGB.
type Color struct {
	Mode ColorMode
	R    uint8 // red, or palette index for ColorIndexed
	G    uint8
	B    uint8
}

// DefaultColor returns the "use theme default" color.
func DefaultColor() Color { return Color{} }

// IndexedColor returns a palette color.
func IndexedColor(i uint8) Color { return Color{Mode: ColorIndexed, R: i} }

// RGBColor returns a 24-bit color.
func RGBColor(r, g, b uint8) Color { return Color{Mode: ColorRGB, R: r, G: g, B: b} }

// Index returns the palette index of an indexed color.
func (c Color) Index() uint8 { return c.R }

// IsDefault reports whether c means "theme default".
func (c Color) IsDefault() bool { return c.Mode == ColorDefault }

// Palette is the 256-entry color table. Entries are always RGB.
type Palette [256]Color

// DefaultPalette returns the xterm-compatible 256-color palette.
func DefaultPalette() Palette {
	var p Palette
	base := [16][3]uint8{
		{0x00, 0x00, 0x00},
		{0xcd, 0x00, 0x00},
		{0x00, 0xcd, 0x00},
		{0xcd, 0xcd, 0x00},
		{0x00, 0x00, 0xee},
		{0xcd, 0x00, 0xcd},
		{0x00, 0xcd, 0xcd},
		{0xe5, 0xe5, 0xe5},
		{0x7f, 0x7f, 0x7f},
		{0xff, 0x00, 0x00},
		{0x00, 0xff, 0x00},
		{0xff, 0xff, 0x00},
		{0x5c, 0x5c, 0xff},
		{0xff, 0x00, 0xff},
		{0x00, 0xff, 0xff},
		{0xff, 0xff, 0xff},
	}
	for i, c := range base {
		p[i] = RGBColor(c[0], c[1], c[2])
	}
	levels := [6]uint8{0, 95, 135, 175, 215, 255}
	for r := 0; r < 6; r++ {
		for g := 0; g < 6; g++ {
			for b := 0; b < 6; b++ {
				p[16+36*r+6*g+b] = RGBColor(levels[r], levels[g], levels[b])
			}
		}
	}
	for i := 0; i < 24; i++ {
		v := uint8(8 + 10*i)
		p[232+i] = RGBColor(v, v, v)
	}
	return p
}

// Reset restores the xterm default palette.
func (p *Palette) Reset() { *p = DefaultPalette() }

// Get returns palette entry i.
func (p *Palette) Get(i uint8) Color { return p[i] }

// Set replaces palette entry i.
func (p *Palette) Set(i uint8, c Color) {
	if c.Mode == ColorRGB {
		p[i] = c
	}
}

// parseColorSpec parses an X11-style color spec ("rgb:RR/GG/BB") or "#RRGGBB".// X11 specs accept 1-4 hex digits per component; shorter values are scaled to
// 8 bits the way xterm does it.
func parseColorSpec(s string) (Color, bool) {
	if strings.HasPrefix(s, "rgb:") {
		parts := strings.Split(s[len("rgb:"):], "/")
		if len(parts) != 3 {
			return Color{}, false
		}
		var v [3]uint8
		for i, part := range parts {
			if len(part) == 0 || len(part) > 4 {
				return Color{}, false
			}
			n, err := strconv.ParseUint(part, 16, 16)
			if err != nil {
				return Color{}, false
			}
			switch len(part) {
			case 1:
				v[i] = uint8(n * 0x11)
			case 2:
				v[i] = uint8(n)
			case 3:
				v[i] = uint8(n >> 4)
			case 4:
				v[i] = uint8(n >> 8)
			}
		}
		return RGBColor(v[0], v[1], v[2]), true
	}
	if strings.HasPrefix(s, "#") {
		hex := s[1:]
		switch len(hex) {
		case 3, 6, 9, 12:
		default:
			return Color{}, false
		}
		per := len(hex) / 3
		var v [3]uint8
		for i := 0; i < 3; i++ {
			part := hex[i*per : (i+1)*per]
			n, err := strconv.ParseUint(part, 16, 16)
			if err != nil {
				return Color{}, false
			}
			switch per {
			case 1:
				// xterm/X11: a single hex digit is scaled by shifting left.
				v[i] = uint8(n << 4)
			case 2:
				v[i] = uint8(n)
			case 3:
				v[i] = uint8(n >> 4)
			case 4:
				v[i] = uint8(n >> 8)
			}
		}
		return RGBColor(v[0], v[1], v[2]), true
	}
	if c, ok := parseX11ColorSpec(strings.ToLower(s)); ok {
		return c, true
	}
	return Color{}, false
}

// ParseColor parses an X11-style color spec ("rgb:RR/GG/BB") or "#RRGGBB".
func ParseColor(s string) (Color, bool) { return parseColorSpec(s) }

// formatColorSpec renders an RGB color the way xterm reports colors in OSC
// replies: rgb:rrrr/gggg/bbbb.
func formatColorSpec(c Color) string {
	if c.Mode != ColorRGB {
		return "rgb:0000/0000/0000"
	}
	return fmt.Sprintf("rgb:%04x/%04x/%04x",
		uint16(c.R)*0x101, uint16(c.G)*0x101, uint16(c.B)*0x101)
}
