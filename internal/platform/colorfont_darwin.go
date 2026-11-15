//go:build darwin

package platform

/*
#cgo LDFLAGS: -framework CoreGraphics -framework CoreText -framework Foundation

#include <stdlib.h>

int term_render_color_glyph(const void *utf8, int len, const char *font_name, int size, int width, int height, unsigned char *out);
*/
import "C"

import (
	"image"
	"unsafe"
)

// ColorGlyph rasterises an emoji cluster into a width x height premultiplied
// RGBA image. fontFamily selects a specific color emoji family; empty uses the
// system emoji fallback. It returns false when CoreText does not select a
// color emoji font or the glyph produces no pixels, so the renderer can keep
// its monochrome fallback.
func ColorGlyph(text string, width, height int, fontFamily string) (image.Image, bool) {
	if text == "" || width < 1 || height < 1 {
		return nil, false
	}
	size := width
	if height < size {
		size = height
	}
	pix := make([]byte, width*height*4)
	ctext := C.CString(text)
	defer C.free(unsafe.Pointer(ctext))
	var cfont *C.char
	if fontFamily != "" {
		cfont = C.CString(fontFamily)
		defer C.free(unsafe.Pointer(cfont))
	}
	if C.term_render_color_glyph(
		unsafe.Pointer(ctext), C.int(len(text)), cfont, C.int(size),
		C.int(width), C.int(height), (*C.uchar)(unsafe.Pointer(&pix[0])),
	) == 0 {
		return nil, false
	}
	// An empty result means the cluster had no drawable pixels (for example a
	// variation selector alone); let the caller use the text path.
	nonEmpty := false
	for i := 3; i < len(pix); i += 4 {
		if pix[i] != 0 {
			nonEmpty = true
			break
		}
	}
	if !nonEmpty {
		return nil, false
	}
	return &image.RGBA{Pix: pix, Stride: width * 4, Rect: image.Rect(0, 0, width, height)}, true
}
