package vt

// Sixel graphics (DEC DCS Ps;Ps;Ps;q ... ST).
//
// The core decodes the sixel stream into raw RGBA pixels and hands it to the
// application through the same ImageEvent path as iTerm2 and kitty images, so
// the UI needs no sixel-specific code. Terminal output is untrusted, so the
// decoder enforces the image caps before allocating anything and bounds the
// amount of work one sequence may perform.
const (
	// sixelMaxRegisters is the DEC color-register count. Registers persist
	// across sequences until RIS or DECSTR, so they live on the Screen.
	sixelMaxRegisters = 256
	// sixelMaxDataBytes matches the parser's DCS payload cap. A larger
	// sequence is discarded by the tokenizer before it reaches this decoder.
	sixelMaxDataBytes = 1 << 20
	// sixelMaxPixels is the area cap for the emitted RGBA buffer. It is the
	// smaller of the generic source-pixel cap and the per-image byte cap
	// divided by four (RGBA is four bytes per pixel).
	sixelMaxPixels = maxImageBytes / 4
	// sixelMaxColumns bounds the columns one sequence may process, including
	// repeats and carriage returns. Without it a tiny payload of repeated
	// `!Pn` runs could make the decoder do unbounded work.
	sixelMaxColumns = sixelMaxPixels / 3
)

// dcsSixel decodes one sixel DCS payload. params is the text before the final
// 'q' (P1;P2;P3, possibly empty) and data is the sixel stream that follows.
func (s *Screen) dcsSixel(params, data []byte) {
	if len(data) > sixelMaxDataBytes {
		return
	}
	// A saturated queue cannot accept this image, so do not decode it. Checking
	// before parsing stops a burst of oversized sequences from redoing the
	// canvas and RGBA work only to be dropped at the end.
	if len(s.events) >= maxPendingEvents || s.pendingImageBytes >= maxPendingImageBytes {
		return
	}
	// P2 selects the background: 0 and 2 paint zero-value pixels with the
	// current background, 1 leaves them transparent.
	opaque := sixelBackgroundParam(params) != 1

	// Registers are copied so a malformed sequence cannot leak palette
	// definitions; a valid sequence commits the copy at the end.
	pal := s.sixelPalette
	color := uint8(0)

	var canvas sixelCanvas
	x, band := 0, 0
	columns := 0
	usedW, usedH := 0, 0
	declaredW, declaredH := 0, 0
	valid := true

	for i := 0; i < len(data) && valid; {
		switch b := data[i]; {
		case b >= '?' && b <= '~':
			// A sixel character paints six vertical pixels at the current
			// column and advances one column.
			if x >= maxImageDimension {
				valid = false
				break
			}
			columns++
			if columns > sixelMaxColumns {
				valid = false
				break
			}
			if usedW < x+1 {
				usedW = x + 1
			}
			if usedH < band*6+6 {
				usedH = band*6 + 6
			}
			if !canvas.ensure(x+1, band*6+6) {
				valid = false
				break
			}
			paintSixel(&canvas, x, band, b-'?', pal[color])
			x++
			i++
		case b == '!':
			// Repeat count followed by one sixel character.
			i++
			n, next, ok := parseSixelNumber(data, i)
			if !ok || next >= len(data) {
				valid = false
				break
			}
			ch := data[next]
			if ch < '?' || ch > '~' {
				valid = false
				break
			}
			if n < 1 {
				n = 1
			}
			if x+n > maxImageDimension {
				valid = false
				break
			}
			columns += n
			if columns > sixelMaxColumns {
				valid = false
				break
			}
			if usedW < x+n {
				usedW = x + n
			}
			if usedH < band*6+6 {
				usedH = band*6 + 6
			}
			if !canvas.ensure(x+n, band*6+6) {
				valid = false
				break
			}
			bits := ch - '?'
			if bits != 0 {
				for k := 0; k < n; k++ {
					paintSixel(&canvas, x+k, band, bits, pal[color])
				}
			}
			x += n
			i = next + 1
		case b == '#':
			// Color introducer: #Pc selects, #Pc;Pu;Px;Py;Pz defines.
			i++
			pc, next, ok := parseSixelNumber(data, i)
			if !ok {
				valid = false
				break
			}
			i = next
			if i < len(data) && data[i] == ';' {
				var vals [4]int
				for k := 0; k < 4; k++ {
					if i >= len(data) || data[i] != ';' {
						ok = false
						break
					}
					i++
					v, ni, okNum := parseSixelNumber(data, i)
					if !okNum {
						ok = false
						break
					}
					vals[k] = v
					i = ni
				}
				if !ok {
					valid = false
					break
				}
				if pc < sixelMaxRegisters {
					switch vals[0] {
					case 1: // HLS: hue 0-360, lightness 0-100, saturation 0-100.
						pal[pc] = hlsToRGB(vals[1], vals[2], vals[3])
					case 2: // RGB percentages.
						pal[pc] = rgbPercent(vals[1], vals[2], vals[3])
					}
				}
			}
			if pc < sixelMaxRegisters {
				color = uint8(pc)
			}
		case b == '"':
			// Raster attributes: "Pan;Pad;Ph;Pv. Pan:Pad is the pixel aspect
			// ratio (ignored; pixels are square) and Ph/Pv are the raster size.
			i++
			var vals [4]int
			for k := 0; k < 4; k++ {
				v, next, ok := parseSixelNumber(data, i)
				if !ok {
					valid = false
					break
				}
				vals[k] = v
				i = next
				if k < 3 {
					if i >= len(data) || data[i] != ';' {
						valid = false
						break
					}
					i++
				}
			}
			if !valid {
				break
			}
			if vals[2] > maxImageDimension || vals[3] > maxImageDimension ||
				int64(vals[2])*int64(vals[3]) > sixelMaxPixels {
				valid = false
				break
			}
			declaredW, declaredH = vals[2], vals[3]
		case b == '$':
			// Graphics carriage return: back to the left edge of the band.
			x = 0
			i++
		case b == '-':
			// Graphics new line: next six-pixel band, left edge.
			x = 0
			band++
			if band*6 > maxImageDimension {
				valid = false
				break
			}
			i++
		default:
			// Bytes outside the sixel alphabet are skipped.
			i++
		}
	}

	if !valid {
		return
	}
	// Commit register definitions only for a well-formed sequence.
	s.sixelPalette = pal

	w := max(usedW, declaredW)
	h := max(usedH, declaredH)
	if w <= 0 || h <= 0 || w > maxImageDimension || h > maxImageDimension {
		return
	}
	if int64(w)*int64(h) > sixelMaxPixels || w*h*4 > maxImageBytes {
		return
	}
	// Do not decode and allocate for an image the event queue cannot accept.
	// This also bounds repeated full-size sequences in one Write.
	need := int64(w) * int64(h) * 4
	if len(s.events) >= maxPendingEvents || int64(s.pendingImageBytes)+need > maxPendingImageBytes {
		return
	}

	rgba := canvas.render(w, h, opaque, s.sixelBackground())
	cellW, cellH := s.imageCellSize()
	cols := min(max(ceilDiv(w, cellW), 1), maxImageCols)
	rows := min(max(ceilDiv(h, cellH), 1), maxImageRows)
	s.emitPlacedImage(rgba, "rgba", w, h, w, h, cols, rows, true)
}

// splitSixelDCS recognizes a sixel DCS body and separates its introducer
// parameters from the stream. The final byte 'q' follows an optional
// semicolon-separated parameter list.
func splitSixelDCS(payload []byte) (params, data []byte, ok bool) {
	i := 0
	for i < len(payload) && (payload[i] == ';' || (payload[i] >= '0' && payload[i] <= '9')) {
		i++
	}
	if i < len(payload) && payload[i] == 'q' {
		return payload[:i], payload[i+1:], true
	}
	return nil, nil, false
}

// sixelBackgroundParam returns P2 (the second DCS parameter), or 0 when it is
// omitted or malformed.
func sixelBackgroundParam(params []byte) int {
	p2, field := 0, 0
	for i := 0; i < len(params); {
		v, next, ok := parseSixelNumber(params, i)
		if !ok {
			return 0
		}
		if field == 1 {
			p2 = v
		}
		field++
		i = next
		if i < len(params) && params[i] == ';' {
			i++
			continue
		}
		break
	}
	return p2
}

// parseSixelNumber parses a decimal run. Values are capped so absurd numbers
// cannot overflow; callers reject the values that matter for sizing.
func parseSixelNumber(data []byte, i int) (value, next int, ok bool) {
	start := i
	v := 0
	for i < len(data) && data[i] >= '0' && data[i] <= '9' {
		if v < maxCSIParamValue {
			v = v*10 + int(data[i]-'0')
			if v > maxCSIParamValue {
				v = maxCSIParamValue
			}
		}
		i++
	}
	if i == start {
		return 0, start, false
	}
	return v, i, true
}

// paintSixel paints the set bits of one sixel character. Bits 0..5 map to rows
// top to bottom of the current band.
func paintSixel(c *sixelCanvas, x, band int, bits byte, rgb [3]byte) {
	base := band * 6
	for k := 0; k < 6; k++ {
		if bits&(1<<uint(k)) != 0 {
			c.set(x, base+k, rgb)
		}
	}
}

// sixelCanvas is a growable RGBA surface. Unpainted pixels stay at alpha 0 so
// a P2=1 image composes as transparent.
type sixelCanvas struct {
	w, h int
	pix  []byte
}

// ensure grows the canvas to cover w by h pixels, respecting the dimension,
// area and byte caps. Growth is amortized so a long sixel line does not
// reallocate once per column.
func (c *sixelCanvas) ensure(w, h int) bool {
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	if w > maxImageDimension || h > maxImageDimension {
		return false
	}
	if int64(w)*int64(h) > sixelMaxPixels {
		return false
	}
	if w <= c.w && h <= c.h {
		return true
	}
	nw, nh := c.w, c.h
	if w > nw {
		nw = sixelGrow(nw, w, 64)
	}
	if h > nh {
		nh = sixelGrow(nh, h, 6)
	}
	if nw > maxImageDimension || nh > maxImageDimension ||
		int64(nw)*int64(nh) > sixelMaxPixels {
		nw, nh = w, h
	}
	buf := make([]byte, nw*nh*4)
	for y := 0; y < c.h; y++ {
		copy(buf[y*nw*4:(y*nw+c.w)*4], c.pix[y*c.w*4:(y+1)*c.w*4])
	}
	c.pix, c.w, c.h = buf, nw, nh
	return true
}

// sixelGrow chooses the next capacity: a step-aligned minimum, then doubling
// until it covers want.
func sixelGrow(cur, want, step int) int {
	n := cur
	if n < step {
		n = step
	}
	for n < want {
		if n > maxImageDimension/2 {
			n = want
			break
		}
		n *= 2
	}
	if n < want {
		n = want
	}
	return n
}

func (c *sixelCanvas) set(x, y int, rgb [3]byte) {
	if x < 0 || y < 0 || x >= c.w || y >= c.h {
		return
	}
	i := (y*c.w + x) * 4
	c.pix[i] = rgb[0]
	c.pix[i+1] = rgb[1]
	c.pix[i+2] = rgb[2]
	c.pix[i+3] = 0xff
}

// render crops the canvas to w by h and, for an opaque background, fills
// unpainted pixels with bg. The returned buffer is freshly allocated so the
// event can own it.
func (c *sixelCanvas) render(w, h int, opaque bool, bg [3]byte) []byte {
	out := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		dst := out[y*w*4 : (y+1)*w*4]
		if y < c.h {
			n := min(w, c.w)
			copy(dst[:n*4], c.pix[y*c.w*4:(y*c.w+n)*4])
		}
		if !opaque {
			continue
		}
		for x := 0; x < w; x++ {
			i := x * 4
			if dst[i+3] == 0 {
				dst[i] = bg[0]
				dst[i+1] = bg[1]
				dst[i+2] = bg[2]
				dst[i+3] = 0xff
			}
		}
	}
	return out
}

// sixelBackground resolves the current background color for P2=0/2 fills.
func (s *Screen) sixelBackground() [3]byte {
	c := s.pen.BG
	if c.Mode == ColorIndexed {
		c = s.palette[c.R]
	}
	if c.Mode != ColorRGB {
		c = s.defaultBG
	}
	if c.Mode != ColorRGB {
		return [3]byte{}
	}
	return [3]byte{c.R, c.G, c.B}
}

// defaultSixelPalette is the VT340 default color map (Programmer Reference
// Manual, Table 2-3), stored as RGB percentages. Registers 16-255 default to
// black. Percentages are converted the way xterm scales them.
func defaultSixelPalette() [256][3]byte {
	percent := [16][3]int{
		{0, 0, 0},
		{20, 20, 80},
		{80, 13, 13},
		{20, 80, 20},
		{80, 20, 80},
		{20, 80, 80},
		{80, 80, 20},
		{53, 53, 53},
		{26, 26, 26},
		{33, 33, 100},
		{100, 26, 26},
		{33, 100, 33},
		{100, 33, 100},
		{33, 100, 100},
		{100, 100, 33},
		{80, 80, 80},
	}
	var p [256][3]byte
	for i, c := range percent {
		p[i] = [3]byte{percentTo8(c[0]), percentTo8(c[1]), percentTo8(c[2])}
	}
	return p
}

// rgbPercent converts DEC's 0-100 RGB percentages to 8-bit components.
func rgbPercent(r, g, b int) [3]byte {
	return [3]byte{percentTo8(r), percentTo8(g), percentTo8(b)}
}

func percentTo8(p int) byte {
	switch {
	case p <= 0:
		return 0
	case p >= 100:
		return 255
	default:
		return byte((p*255 + 50) / 100)
	}
}

// hlsToRGB converts DEC HLS (hue 0-360, lightness 0-100, saturation 0-100) to
// 8-bit RGB using the standard HLS mapping.
func hlsToRGB(h, l, s int) [3]byte {
	hue := float64(clampInt(h, 360)) / 360.0
	light := float64(clampInt(l, 100)) / 100.0
	sat := float64(clampInt(s, 100)) / 100.0
	if sat == 0 {
		v := percentTo8(clampInt(l, 100))
		return [3]byte{v, v, v}
	}
	q := light * (1 + sat)
	if light >= 0.5 {
		q = light + sat - light*sat
	}
	p := 2*light - q
	return [3]byte{
		hlsChannel(p, q, hue+1.0/3),
		hlsChannel(p, q, hue),
		hlsChannel(p, q, hue-1.0/3),
	}
}

func hlsChannel(p, q, t float64) byte {
	if t < 0 {
		t++
	}
	if t > 1 {
		t--
	}
	var v float64
	switch {
	case t < 1.0/6:
		v = p + (q-p)*6*t
	case t < 1.0/2:
		v = q
	case t < 2.0/3:
		v = p + (q-p)*(2.0/3-t)*6
	default:
		v = p
	}
	switch {
	case v <= 0:
		return 0
	case v >= 1:
		return 255
	default:
		return byte(v*255 + 0.5)
	}
}

func clampInt(v, hi int) int {
	if v < 0 {
		return 0
	}
	if v > hi {
		return hi
	}
	return v
}
