package vt

// sgr applies a Select Graphic Rendition sequence (CSI ... m).
//
// params holds the parser's parameter groups: one group per semicolon-separated
// parameter, with colon-separated sub-parameters inside each group. Omitted
// values are -1; see param and subparam.
//
// SGR only mutates the pen. Printing copies the pen into each cell, so no row
// or damage bookkeeping belongs here.
func (s *Screen) sgr(params [][]int) {
	if len(params) == 0 {
		s.sgrReset()
		return
	}
	for i := 0; i < len(params); i++ {
		switch code := param(params, i, 0); {
		case code == 0:
			s.sgrReset()

		case code == 1:
			s.pen.Attr |= AttrBold
		case code == 2:
			s.pen.Attr |= AttrFaint
		case code == 3:
			s.pen.Attr |= AttrItalic
		case code == 4:
			sgrSetUnderline(&s.pen, subparam(params, i, 1, -1))
		case code == 5 || code == 6:
			s.pen.Attr |= AttrBlink
		case code == 7:
			s.pen.Attr |= AttrReverse
		case code == 8:
			s.pen.Attr |= AttrConceal
		case code == 9:
			s.pen.Attr |= AttrStrike

		case code == 21:
			sgrSetUnderline(&s.pen, 2)
		case code == 22:
			s.pen.Attr &^= AttrBold | AttrFaint
		case code == 23:
			s.pen.Attr &^= AttrItalic
		case code == 24:
			sgrSetUnderline(&s.pen, 0)
		case code == 25:
			s.pen.Attr &^= AttrBlink
		case code == 27:
			s.pen.Attr &^= AttrReverse
		case code == 28:
			s.pen.Attr &^= AttrConceal
		case code == 29:
			s.pen.Attr &^= AttrStrike

		case code >= 30 && code <= 37:
			s.pen.FG = IndexedColor(uint8(code - 30))
		case code == 38:
			c, n, ok := sgrExtendedColor(params, i)
			if ok {
				s.pen.FG = c
			}
			i += n
		case code == 39:
			s.pen.FG = DefaultColor()
		case code >= 40 && code <= 47:
			s.pen.BG = IndexedColor(uint8(code - 40))
		case code == 48:
			c, n, ok := sgrExtendedColor(params, i)
			if ok {
				s.pen.BG = c
			}
			i += n
		case code == 49:
			s.pen.BG = DefaultColor()

		case code == 51 || code == 52 || code == 54:
			// Framed and encircled are v2; accept and ignore.
		case code == 53:
			s.pen.Attr |= AttrOverline
		case code == 55:
			s.pen.Attr &^= AttrOverline

		case code == 58:
			c, n, ok := sgrExtendedColor(params, i)
			if ok {
				s.pen.UL = c
			}
			i += n
		case code == 59:
			s.pen.UL = DefaultColor()

		case code >= 90 && code <= 97:
			s.pen.FG = IndexedColor(uint8(code - 90 + 8))
		case code >= 100 && code <= 107:
			s.pen.BG = IndexedColor(uint8(code - 100 + 8))

		default:
			// Unknown codes are ignored.
		}
	}
}

// sgrReset returns the pen to its default graphic rendition. The protection
// bits are not SGR state: SPA/EPA and DECSCA set them, and SGR 0 (or an empty
// SGR) must leave them in effect so following text stays protected.
func (s *Screen) sgrReset() {
	keep := s.pen.Attr & (AttrProtected | AttrDecProtected)
	s.pen.Reset()
	s.pen.Attr = keep
}

// sgrExtendedColor parses an extended color at params[i]: one of 38 (foreground),
// 48 (background) or 58 (underline color).
//
// It returns the parsed color, the number of additional parameter groups the
// color consumed, and whether a color was recognized. Incomplete semicolon
// forms report ok == false but still consume the groups that were present, so
// their remnants are not mistaken for standalone SGR codes.
func sgrExtendedColor(params [][]int, i int) (Color, int, bool) {
	if i < 0 || i >= len(params) {
		return DefaultColor(), 0, false
	}

	// Colon form: 38:5:n, 38:2:r:g:b and 38:2::r:g:b. All live in one group.
	if group := params[i]; len(group) > 1 {
		switch subparam(params, i, 1, 0) {
		case 5:
			return IndexedColor(sgrClamp8(subparam(params, i, 2, 0))), 0, true
		case 2:
			if len(group) >= 6 {
				// 38:2::r:g:b (or 38:2:cs:r:g:b); skip the color-space id.
				return RGBColor(
					sgrClamp8(subparam(params, i, 3, 0)),
					sgrClamp8(subparam(params, i, 4, 0)),
					sgrClamp8(subparam(params, i, 5, 0)),
				), 0, true
			}
			return RGBColor(
				sgrClamp8(subparam(params, i, 2, 0)),
				sgrClamp8(subparam(params, i, 3, 0)),
				sgrClamp8(subparam(params, i, 4, 0)),
			), 0, true
		}
		return DefaultColor(), 0, false
	}

	// Semicolon form: 38;5;n or 38;2;r;g;b spread over several groups.
	if i+1 >= len(params) {
		return DefaultColor(), 0, false
	}
	switch param(params, i+1, 0) {
	case 5:
		if i+2 >= len(params) {
			return DefaultColor(), 1, false
		}
		return IndexedColor(sgrClamp8(param(params, i+2, 0))), 2, true
	case 2:
		have := len(params) - (i + 2)
		if have < 0 {
			have = 0
		}
		if have < 3 {
			return DefaultColor(), 1 + have, false
		}
		return RGBColor(
			sgrClamp8(param(params, i+2, 0)),
			sgrClamp8(param(params, i+3, 0)),
			sgrClamp8(param(params, i+4, 0)),
		), 4, true
	default:
		// Not a color space we know; drop the selector, keep scanning.
		return DefaultColor(), 1, false
	}
}

// sgrSetUnderline applies underline style style (an SGR 4:x sub-parameter,
// where -1 means plain 4) and keeps AttrUnderline in sync with it.
func sgrSetUnderline(p *Pen, style int) {
	var u UnderlineStyle
	switch style {
	case 0:
		u = UnderlineNone
	case 2:
		u = UnderlineDouble
	case 3:
		u = UnderlineCurly
	case 4:
		u = UnderlineDotted
	case 5:
		u = UnderlineDashed
	default:
		u = UnderlineSingle
	}
	p.Underline = u
	if u == UnderlineNone {
		p.Attr &^= AttrUnderline
	} else {
		p.Attr |= AttrUnderline
	}
}

// sgrClamp8 clamps a color component to 0..255. Omitted (-1) components
// become 0.
func sgrClamp8(v int) uint8 {
	switch {
	case v < 0:
		return 0
	case v > 255:
		return 255
	default:
		return uint8(v)
	}
}
