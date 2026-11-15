package vt

import "unicode/utf8"

// Write feeds terminal output into the screen and returns bytes that must be
// written back to the PTY (terminal query replies). The returned slice is
// valid until the next call to Write; copy it if you need to keep it.
//
// Write is incremental and chunk-invariant: splitting the same input across
// calls yields the same screen state and the same concatenated replies.
func (s *Screen) Write(p []byte) []byte {
	s.replies = s.replies[:0]
	for _, b := range p {
		s.feed(b)
	}
	return s.replies
}

type parserState uint8

const (
	stGround parserState = iota
	stEscape
	stCSI
	stOSC
	stDCS
	stAPC
)

type parser struct {
	state parserState

	// CSI parameter groups. A group is one semicolon-separated parameter;
	// colons split a group into sub-parameters. -1 marks an omitted value.
	params    [][]int
	groupPool [][]int
	groupN    int
	curGroup  []int
	curVal    int
	prefix    byte
	started   bool
	trailing  bool

	inter []byte

	// OSC/DCS/APC payload.
	str         []byte
	strEsc      bool
	strOverflow bool
}

func (p *parser) reset() {
	p.state = stGround
	p.resetCSI()
	p.str = p.str[:0]
	p.strEsc = false
	p.strOverflow = false
}

func (p *parser) resetCSI() {
	if p.params == nil {
		p.params = make([][]int, 0, 16)
	} else {
		p.params = p.params[:0]
	}
	p.groupN = 0
	p.beginGroup()
	p.curVal = -1
	p.prefix = 0
	p.started = false
	p.trailing = false
	p.inter = p.inter[:0]
}

// beginGroup makes the next parameter group reuse a pooled slice.
func (p *parser) beginGroup() {
	if p.groupN < len(p.groupPool) {
		p.curGroup = p.groupPool[p.groupN][:0]
		return
	}
	p.curGroup = make([]int, 0, 8)
	p.groupPool = append(p.groupPool, p.curGroup)
}

func (p *parser) endValue() {
	p.curGroup = append(p.curGroup, p.curVal)
	p.curVal = -1
	p.trailing = true
}

func (p *parser) endGroup() {
	p.params = append(p.params, p.curGroup)
	p.groupN++
	p.beginGroup()
}

func (p *parser) finishParams() {
	if p.curVal >= 0 || p.trailing {
		p.curGroup = append(p.curGroup, p.curVal)
	}
	if len(p.curGroup) > 0 {
		p.params = append(p.params, p.curGroup)
	}
	p.curVal = -1
	p.trailing = false
	// curGroup stays pooled; resetCSI re-begins it after dispatch.
}

// param returns the first value of parameter i, or def when it is missing or
// omitted.
func param(params [][]int, i, def int) int {
	if i < 0 || i >= len(params) {
		return def
	}
	group := params[i]
	if len(group) == 0 || group[0] < 0 {
		return def
	}
	return group[0]
}

// subparam returns sub-parameter i of group, or def when missing.
func subparam(params [][]int, group, i, def int) int {
	if group < 0 || group >= len(params) {
		return def
	}
	values := params[group]
	if i < 0 || i >= len(values) || values[i] < 0 {
		return def
	}
	return values[i]
}

// paramCount returns the number of parameter groups.
func paramCount(params [][]int) int { return len(params) }

func (s *Screen) feed(b byte) {
	switch s.parser.state {
	case stGround:
		s.feedGround(b)
	case stEscape:
		s.feedEscape(b)
	case stCSI:
		s.feedCSI(b)
	case stOSC:
		s.feedString(b, true, 1<<20, s.oscDispatch)
	case stDCS:
		s.feedString(b, false, 1<<20, s.dcsDispatch)
	case stAPC:
		s.feedString(b, false, 1<<20, nil)
	}
}

func (s *Screen) feedGround(b byte) {
	if s.utf8n > 0 {
		if b >= 0x80 && b < 0xc0 {
			if s.utf8n < utf8.UTFMax {
				s.utf8buf[s.utf8n] = b
				s.utf8n++
			}
			if utf8.FullRune(s.utf8buf[:s.utf8n]) {
				r, _ := utf8.DecodeRune(s.utf8buf[:s.utf8n])
				s.utf8n = 0
				if r == utf8.RuneError {
					r = '�'
				}
				s.printRune(r)
			}
			return
		}
		// Invalid continuation: emit a replacement and reprocess b.
		s.utf8n = 0
		s.printRune(utf8.RuneError)
	}

	switch {
	case b == 0x1b:
		s.parser.state = stEscape
		s.parser.inter = s.parser.inter[:0]
		s.pending.valid = false
	case b < 0x20:
		s.executeC0(b)
	case b == 0x7f:
		// DEL in the data stream is ignored.
	case b < 0x80:
		s.printASCII(b)
	case b < 0xc0:
		// Stray continuation byte.
	default:
		s.utf8buf[0] = b
		s.utf8n = 1
	}
}

func (s *Screen) executeC0(b byte) {
	s.pending.valid = false
	switch b {
	case 0x07: // BEL
		s.emit(Event{Kind: EventBell})
	case 0x08: // BS
		if s.cursor.x > s.left {
			s.cursor.x--
		}
		s.cursor.pendingWrap = false
		s.markRow(s.cursor.y)
	case 0x09: // HT
		s.tabForward(1)
	case 0x0a, 0x0b, 0x0c: // LF, VT, FF
		s.lineFeed()
	case 0x0d: // CR
		x := s.left
		if !s.modes.Origin && s.cursor.x < s.left {
			// xterm: a cursor left of the left margin returns to column 0.
			x = 0
		}
		s.cursor.x = x
		s.cursor.pendingWrap = false
		s.markRow(s.cursor.y)
	case 0x0e: // SO
		s.charset = 1
	case 0x0f: // SI
		s.charset = 0
	}
}

func (s *Screen) feedEscape(b byte) {
	p := &s.parser
	s.pending.valid = false
	switch {
	case b == 0x1b:
		p.inter = p.inter[:0]
	case b == '[':
		p.state = stCSI
		p.resetCSI()
	case b == ']':
		p.state = stOSC
		s.beginString()
	case b == 'P':
		p.state = stDCS
		s.beginString()
	case b == '_', b == '^', b == 'X':
		// APC, PM and SOS are consumed and discarded.
		p.state = stAPC
		s.beginString()
	case b >= 0x20 && b <= 0x2f:
		if len(p.inter) < 2 {
			p.inter = append(p.inter, b)
		}
	case b >= 0x30 && b <= 0x7e:
		inter := p.inter
		p.state = stGround
		p.inter = p.inter[:0]
		s.escDispatch(inter, b)
	default:
		p.state = stGround
		p.inter = p.inter[:0]
	}
}

func (s *Screen) beginString() {
	p := &s.parser
	p.str = p.str[:0]
	p.strEsc = false
	p.strOverflow = false
}

func (s *Screen) feedString(b byte, osc bool, limit int, dispatch func([]byte)) {
	p := &s.parser
	if p.strEsc {
		p.strEsc = false
		if b == '\\' {
			s.finishString(dispatch)
			return
		}
		if !p.strOverflow && len(p.str)+2 <= limit {
			p.str = append(p.str, 0x1b, b)
		} else {
			p.strOverflow = true
		}
		return
	}
	switch {
	case b == 0x1b:
		p.strEsc = true
	case b == 0x18 || b == 0x1a: // CAN, SUB abort the string
		p.state = stGround
		p.str = p.str[:0]
		p.strOverflow = false
	case osc && b == 0x07:
		s.finishString(dispatch)
	default:
		if !p.strOverflow {
			if len(p.str) >= limit {
				p.strOverflow = true
			} else {
				p.str = append(p.str, b)
			}
		}
	}
}

func (s *Screen) finishString(dispatch func([]byte)) {
	p := &s.parser
	data := p.str
	overflow := p.strOverflow
	p.state = stGround
	p.str = p.str[:0]
	p.strEsc = false
	p.strOverflow = false
	if dispatch != nil && !overflow {
		dispatch(data)
	}
}

func (s *Screen) feedCSI(b byte) {
	p := &s.parser
	switch {
	case b == 0x1b:
		p.state = stEscape
		p.inter = p.inter[:0]
	case b == 0x18 || b == 0x1a:
		p.state = stGround
		p.resetCSI()
	case b < 0x20:
		s.executeC0(b)
	case b >= 0x20 && b <= 0x2f:
		if len(p.inter) < 2 {
			p.inter = append(p.inter, b)
		}
	case b >= 0x30 && b <= 0x3f:
		switch {
		case b >= 0x3c: // < = > ?
			if !p.started && p.prefix == 0 {
				p.prefix = b
				p.started = true
			}
		case b <= 0x39: // digit
			if p.curVal < 0 {
				p.curVal = 0
			}
			if p.curVal < 1<<20 {
				p.curVal = p.curVal*10 + int(b-'0')
			}
			p.started = true
			p.trailing = false
		default: // ':' or ';'
			p.endValue()
			if b == ';' {
				p.endGroup()
			}
			p.started = true
		}
	case b >= 0x40 && b <= 0x7e:
		p.finishParams()
		prefix, params, inter := p.prefix, p.params, p.inter
		p.state = stGround
		s.csiDispatch(prefix, params, inter, b)
		p.resetCSI()
	default:
		p.state = stGround
		p.resetCSI()
	}
}
