//go:build !darwin

package platform

import "image"

// ColorGlyph reports no color rasterizer on this platform yet. Linux can gain
// a FreeType/Noto Color Emoji path without changing the renderer interface.
func ColorGlyph(string, int, int, string) (image.Image, bool) { return nil, false }
