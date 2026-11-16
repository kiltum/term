package render

import (
	"image"
	"image/draw"
	"runtime"

	xdraw "golang.org/x/image/draw"
)

const (
	// maxColorGlyphs bounds the rasterized emoji cache. Each entry is one
	// cell-sized RGBA image; clearing the map releases all of them.
	maxColorGlyphs = 256
)

// colorJob is one pending emoji rasterization handed to the worker.
type colorJob struct {
	key           glyphKey
	text          string
	width, height int
}

// drawColorGlyph draws an emoji cluster when the platform supplies a color
// image. It returns false for text presentation and for clusters the
// monochrome chain already covers, keeping normal text on the fast path. With
// an Invalidate callback the raster happens on a worker goroutine and this
// frame keeps the monochrome placeholder.
func (r *Renderer) drawColorGlyph(ch rune, text string, cells int, rect image.Rectangle) bool {
	if r.colorGlyph == nil {
		return false
	}
	cluster := text
	if cluster == "" {
		if ch == 0 {
			return false
		}
		cluster = string(ch)
	}
	probe := firstRune(ch, text)
	presentation := emojiPresentation(cluster)
	if !presentation && r.covered(probe) {
		return false
	}
	key := glyphKey{text: cluster, r: ch, cells: cells}

	r.colorMu.Lock()
	if img, ok := r.colorGlyphs[key]; ok {
		r.colorMu.Unlock()
		draw.Draw(r.img, rect, img, img.Bounds().Min, draw.Over)
		return true
	}
	if _, missed := r.colorMiss[key]; missed {
		r.colorMu.Unlock()
		return false
	}
	if r.colorCh != nil {
		if r.colorPending[key] {
			r.colorMu.Unlock()
			return false
		}
		r.colorPending[key] = true
		r.colorMu.Unlock()
		job := colorJob{key: key, text: cluster, width: rect.Dx(), height: rect.Dy()}
		select {
		case r.colorCh <- job:
		case <-r.colorStop:
			r.colorMu.Lock()
			delete(r.colorPending, key)
			r.colorMu.Unlock()
		default:
			// Queue full: drop the request; the next frame can retry.
			r.colorMu.Lock()
			delete(r.colorPending, key)
			r.colorMu.Unlock()
		}
		return false
	}
	r.colorMu.Unlock()

	// Synchronous path: no event loop to wake, so the frame waits.
	src, ok := r.colorGlyph(cluster, rect.Dx(), rect.Dy())
	if !ok {
		// Remember that this cluster has no color glyph so a rare missing
		// character does not call CoreText again on every frame.
		r.colorMu.Lock()
		if len(r.colorMiss) >= maxColorGlyphs {
			clear(r.colorMiss)
		}
		r.colorMiss[key] = struct{}{}
		r.colorMu.Unlock()
		return false
	}
	img := colorImage(src, rect.Dx(), rect.Dy())
	r.colorMu.Lock()
	if len(r.colorGlyphs) >= maxColorGlyphs {
		clear(r.colorGlyphs)
	}
	r.colorGlyphs[key] = img
	r.colorMu.Unlock()
	draw.Draw(r.img, rect, img, img.Bounds().Min, draw.Over)
	return true
}

// colorImage normalizes a provider result to a width x height RGBA image.
func colorImage(src image.Image, width, height int) *image.RGBA {
	if rgba, ok := src.(*image.RGBA); ok && rgba.Bounds().Dx() == width && rgba.Bounds().Dy() == height {
		return rgba
	}
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
	return dst
}

// colorWorker rasterises emoji off the frame goroutine. One worker per
// renderer keeps platform font APIs single-threaded.
func (r *Renderer) colorWorker() {
	// Keep the platform font APIs on one OS thread. CoreText's font and strike
	// caches are per-thread; hopping threads made some emoji take a second to
	// initialise again.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for {
		select {
		case job := <-r.colorCh:
			src, ok := r.colorGlyph(job.text, job.width, job.height)
			var img *image.RGBA
			if ok {
				img = colorImage(src, job.width, job.height)
			}
			r.colorMu.Lock()
			delete(r.colorPending, job.key)
			if img != nil {
				if len(r.colorGlyphs) >= maxColorGlyphs {
					clear(r.colorGlyphs)
				}
				r.colorGlyphs[job.key] = img
				r.colorReady.Store(true)
			} else {
				if len(r.colorMiss) >= maxColorGlyphs {
					clear(r.colorMiss)
				}
				r.colorMiss[job.key] = struct{}{}
			}
			r.colorMu.Unlock()
			if img != nil && r.invalidate != nil {
				r.invalidate()
			}
		case <-r.colorStop:
			return
		}
	}
}

// emojiPresentation reports whether a cluster should use the color emoji
// rasterizer. VS15 forces text presentation, VS16 forces emoji presentation,
// and otherwise the Unicode default-emoji ranges decide.
func emojiPresentation(text string) bool {
	first := rune(0)
	hasVS15, hasVS16 := false, false
	for i, r := range text {
		if i == 0 {
			first = r
		}
		switch r {
		case 0xFE0E:
			hasVS15 = true
		case 0xFE0F:
			hasVS16 = true
		}
	}
	if hasVS15 {
		return false
	}
	if hasVS16 {
		return true
	}
	return isEmojiRune(first)
}

// isEmojiRune reports the Emoji_Presentation ranges plus the astral emoji
// blocks. Text-presentation symbols such as heart or star need VS16 to become
// color emoji, which the caller checks separately.
func isEmojiRune(r rune) bool {
	if r >= 0x1F000 && r <= 0x1FAFF {
		return true
	}
	switch {
	case r == 0x231A || r == 0x231B,
		r >= 0x23E9 && r <= 0x23EC,
		r == 0x23F0 || r == 0x23F3,
		r >= 0x25FD && r <= 0x25FE,
		r >= 0x2614 && r <= 0x2615,
		r >= 0x2648 && r <= 0x2653,
		r == 0x267F || r == 0x2693,
		r == 0x26A1,
		r == 0x26AA || r == 0x26AB,
		r == 0x26BD || r == 0x26BE,
		r == 0x26C4 || r == 0x26C5,
		r == 0x26CE || r == 0x26D4 || r == 0x26EA,
		r == 0x26F2 || r == 0x26F3 || r == 0x26F5 || r == 0x26FA || r == 0x26FD,
		r == 0x2705,
		r == 0x270A || r == 0x270B,
		r == 0x2728,
		r == 0x274C || r == 0x274E,
		r >= 0x2753 && r <= 0x2755,
		r == 0x2757,
		r >= 0x2795 && r <= 0x2797,
		r == 0x27B0 || r == 0x27BF,
		r == 0x2B1B || r == 0x2B1C,
		r == 0x2B50 || r == 0x2B55:
		return true
	}
	return false
}
