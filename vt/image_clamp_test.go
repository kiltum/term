package vt

import (
	"encoding/base64"
	"math"
	"testing"
	"time"
)

// TestItermDimensionOverflowClamped pins the pixel-cap math against int64
// overflow: a width near MaxInt must clamp to the dimension and pixel caps,
// not bypass them via a wrapped area product.
func TestItermDimensionOverflowClamped(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString(testPNG(t, 4, 4))
	tm := newTerm(20, 10)
	tm.s.SetCellSize(10, 20)
	// width=9223372036854775807px previously wrapped int64 math in both
	// itermDimension's aspect ratio and clampImagePixels' area check.
	tm.write("\x1b]1337;File=inline=1;width=9223372036854775807px:" + encoded + "\a")
	events := imageEvents(tm.s)
	if len(events) != 1 {
		t.Fatalf("image events = %d, want 1", len(events))
	}
	ev := events[0]
	if ev.DisplayWidth > maxImageDimension || ev.DisplayHeight > maxImageDimension {
		t.Fatalf("display = %dx%d, want both <= %d", ev.DisplayWidth, ev.DisplayHeight, maxImageDimension)
	}
	if dw, dh := float64(ev.DisplayWidth), float64(ev.DisplayHeight); dw*dh > float64(maxImagePixels)*1.5 {
		t.Fatalf("display %dx%d exceeds the %d pixel cap", ev.DisplayWidth, ev.DisplayHeight, maxImagePixels)
	}
}

// TestClampImagePixelsOverflow pins the pure clamp against wrapped products.
func TestClampImagePixelsOverflow(t *testing.T) {
	w, h := clampImagePixels(1<<32, 1<<32)
	if w > maxImageDimension || h > maxImageDimension {
		t.Fatalf("clamp(%d,%d) = %d,%d, want dimension caps", 1<<32, 1<<32, w, h)
	}
	if float64(w)*float64(h) > float64(maxImagePixels)*1.5 {
		t.Fatalf("clamp(%d,%d) = %dx%d exceeds the pixel cap", 1<<32, 1<<32, w, h)
	}
	// A sane input keeps its exact size.
	if w, h := clampImagePixels(64, 32); w != 64 || h != 32 {
		t.Fatalf("clamp(64,32) = %d,%d, want 64,32", w, h)
	}
}

// TestX11ColorSpecRejectsNaN pins the NaN rejection: NaN passes every
// v < 0 || v > 1 range check, so it must be dropped at parse time instead of
// silently setting a garbage palette entry.
func TestX11ColorSpecRejectsNaN(t *testing.T) {
	for _, spec := range []string{"nan/nan/nan", "0.5/nan/0.5", "inf/0/0", "-inf/0/0"} {
		if _, ok := parseX11ColorSpec("rgbi:" + spec); ok {
			t.Fatalf("rgbi:%s was accepted", spec)
		}
	}
	if _, ok := parseX11ColorSpec("ciexyz:nan/nan/nan"); ok {
		t.Fatal("ciexyz:nan/nan/nan was accepted")
	}
	// Valid specs still parse.
	if _, ok := parseX11ColorSpec("rgbi:1/0/0"); !ok {
		t.Fatal("rgbi:1/0/0 was rejected")
	}
	if math.IsNaN(0) { // keep math imported for future assertions
		t.Fatal("impossible")
	}
}

// TestTekHVCHugeHueTerminates pins the hue normalization in the TekHVC/Xcms
// HVC conversion. A hue near MaxFloat used to spin the add/subtract-360 loops
// for ~1e308 iterations, hanging the parser on one color spec.
func TestTekHVCHugeHueTerminates(t *testing.T) {
	for _, spec := range []string{
		"tekhvc:1e308/0/0",
		"tekhvc:-1e308/0/0",
		"tekhvc:123.5/50/50",
	} {
		done := make(chan struct{})
		var c Color
		var ok bool
		go func() {
			c, ok = parseX11ColorSpec(spec)
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("%s did not terminate", spec)
		}
		if !ok {
			t.Errorf("%s was rejected", spec)
		}
		_ = c
	}
}
