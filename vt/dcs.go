package vt

import (
	"bytes"
	"encoding/hex"
	"strconv"
)

// dcsMaxTCapKeys bounds how many capability names one XTGETTCAP request may
// process, keeping the reply and the work per request bounded.
const dcsMaxTCapKeys = 64

// dcsTermcaps is the set of XTGETTCAP names answered by v1. Values are the
// literal strings sent back to the application.
var dcsTermcaps = map[string]string{
	"TN":     "term",
	"name":   "term",
	"Co":     "256",
	"colors": "256",
	"RGB":    "8/8/8",
	"Tc":     "1",
}

// dcsDispatch handles the raw payload of a DCS string: the bytes between
// ESC P and ST. v1 understands DECRQSS ("$q"), XTGETTCAP ("+q") and sixel
// graphics (a parameter list followed by the final byte 'q'). Every other DCS
// family (DECUDK, xterm capabilities, ...) is ignored.
func (s *Screen) dcsDispatch(payload []byte) {
	s.finalizePlaceholder()
	if len(payload) == 0 {
		return
	}
	if payload[0] == '$' && len(payload) >= 2 && payload[1] == 'q' {
		s.dcsReqSS(payload[2:])
		return
	}
	if payload[0] == '+' && len(payload) >= 2 && payload[1] == 'q' {
		s.dcsGetTCap(payload[2:])
		return
	}
	if params, data, ok := splitSixelDCS(payload); ok {
		s.dcsSixel(params, data)
	}
}

// dcsReqSS answers a DECRQSS request (the bytes after "$q").
func (s *Screen) dcsReqSS(req []byte) {
	switch string(req) {
	case "m":
		s.replyf("\x1bP1$r%sm\x1b\\", dcsSGR(s.pen))
	case "r":
		top, bottom := s.top, s.bottom
		if top < 0 {
			top = 0
		}
		if bottom < top {
			bottom = top
		}
		if bottom >= s.rows {
			bottom = s.rows - 1
		}
		s.replyf("\x1bP1$r%d;%dr\x1b\\", top+1, bottom+1)
	case " q":
		s.replyf("\x1bP1$r%d q\x1b\\", dcsCursorStyleParam(s.cursorStyle, s.modes.CursorBlink))
	case "\"q": // DECSCA
		v := 0
		if s.pen.Attr&AttrDecProtected != 0 {
			v = 1
		}
		s.replyf("\x1bP1$r%d\"q\x1b\\", v)
	case "\"p": // DECSCL
		level := s.conformanceLevel
		if level > 4 {
			level = 4
		}
		s.replyf("\x1bP1$r%d;%d\"p\x1b\\", 60+level, s.sclControls)
	case "s": // DECSLRM
		if s.modes.LeftRightMargin {
			s.replyf("\x1bP1$r%d;%ds\x1b\\", s.left+1, s.right+1)
		} else {
			s.replyf("\x1bP0$r\x1b\\")
		}
	case "t": // DECSLPP
		s.replyf("\x1bP1$r%dt\x1b\\", s.linesPerPage)
	case "$}": // DECSASD
		s.replyf("\x1bP1$r%d$}\x1b\\", s.statusDisplay)
	case "$~": // DECSSDT
		s.replyf("\x1bP1$r%d$~\x1b\\", s.statusLineType)
	case "*x": // DECSACE
		s.replyf("\x1bP1$r%d*x\x1b\\", s.attrChangeExtent)
	case "*|": // DECSNLS
		s.replyf("\x1bP1$r%d*|\x1b\\", s.linesPerScreen)
	default:
		s.replyf("\x1bP0$r\x1b\\")
	}
}

// dcsGetTCap answers an XTGETTCAP request (the bytes after "+q"). The request
// is a semicolon-separated list of hex-encoded capability names.
func (s *Screen) dcsGetTCap(req []byte) {
	var out []byte
	keys := 0
	for len(req) > 0 && keys < dcsMaxTCapKeys {
		entry := req
		if i := bytes.IndexByte(req, ';'); i >= 0 {
			entry, req = req[:i], req[i+1:]
		} else {
			req = nil
		}
		keys++

		if len(entry) == 0 {
			continue
		}
		name, err := hex.DecodeString(string(entry))
		if err != nil {
			continue
		}
		value, ok := dcsTermcaps[string(name)]
		if !ok {
			continue
		}
		if len(out) > 0 {
			out = append(out, ';')
		}
		// Echo the request's hex casing: some applications match it exactly.
		out = append(out, entry...)
		out = append(out, '=')
		out = hex.AppendEncode(out, []byte(value))
	}
	if len(out) == 0 {
		s.replyf("\x1bP0+r\x1b\\")
		return
	}
	s.replyf("\x1bP1+r%s\x1b\\", out)
}

// dcsSGR renders the current pen as an SGR parameter string without the
// trailing 'm'. It always starts with "0", so an empty pen yields "0".
func dcsSGR(p Pen) string {
	buf := make([]byte, 0, 48)
	buf = append(buf, '0')
	if p.Attr&AttrBold != 0 {
		buf = append(buf, ";1"...)
	}
	if p.Attr&AttrFaint != 0 {
		buf = append(buf, ";2"...)
	}
	if p.Attr&AttrItalic != 0 {
		buf = append(buf, ";3"...)
	}
	if p.Attr&AttrUnderline != 0 {
		switch p.Underline {
		case UnderlineNone, UnderlineSingle:
			buf = append(buf, ";4"...)
		case UnderlineDouble:
			buf = append(buf, ";4:2"...)
		case UnderlineCurly:
			buf = append(buf, ";4:3"...)
		case UnderlineDotted:
			buf = append(buf, ";4:4"...)
		case UnderlineDashed:
			buf = append(buf, ";4:5"...)
		}
	}
	if p.Attr&AttrBlink != 0 {
		buf = append(buf, ";5"...)
	}
	if p.Attr&AttrReverse != 0 {
		buf = append(buf, ";7"...)
	}
	if p.Attr&AttrConceal != 0 {
		buf = append(buf, ";8"...)
	}
	if p.Attr&AttrStrike != 0 {
		buf = append(buf, ";9"...)
	}
	if p.Attr&AttrOverline != 0 {
		buf = append(buf, ";53"...)
	}

	buf = dcsAppendColor(buf, ";38", p.FG)
	buf = dcsAppendColor(buf, ";48", p.BG)
	// Underline color is only meaningful while underline is active.
	if p.Underline != UnderlineNone {
		buf = dcsAppendColor(buf, ";58", p.UL)
	}
	return string(buf)
}

// dcsAppendColor appends an extended color parameter for kind (";38", ";48"
// or ";58"). Default and unrecognized color modes contribute nothing.
func dcsAppendColor(buf []byte, kind string, c Color) []byte {
	switch c.Mode {
	case ColorDefault:
		return buf
	case ColorIndexed:
		buf = append(buf, kind...)
		buf = append(buf, ";5;"...)
		return strconv.AppendUint(buf, uint64(c.R), 10)
	case ColorRGB:
		buf = append(buf, kind...)
		buf = append(buf, ";2;"...)
		buf = strconv.AppendUint(buf, uint64(c.R), 10)
		buf = append(buf, ';')
		buf = strconv.AppendUint(buf, uint64(c.G), 10)
		buf = append(buf, ';')
		return strconv.AppendUint(buf, uint64(c.B), 10)
	}
	return buf
}

// dcsCursorStyleParam maps a cursor style and blink state to the DECSCUSR
// parameter 1..6.
func dcsCursorStyleParam(style CursorStyle, blink bool) int {
	n := 1
	switch style {
	case CursorBlock:
		n = 1
	case CursorUnderline:
		n = 3
	case CursorBar:
		n = 5
	}
	if !blink {
		n++
	}
	return n
}
