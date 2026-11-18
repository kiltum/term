package vt

import (
	"bytes"
	"encoding/hex"
	"strconv"
	"strings"
	"unicode"
)

const (
	// oscMaxTitleRunes bounds sanitized titles and notification text.
	oscMaxTitleRunes = 1024
	// oscMaxClipboard bounds the payload accepted by OSC 52 writes.
	oscMaxClipboard = 100 << 10
	// oscMaxParts bounds the number of semicolon-separated components split
	// out of one OSC payload. A flood of separators cannot allocate an
	// unbounded slice; the final part keeps the remainder verbatim.
	oscMaxParts = 1024
)

// dynamicColor returns the current value of a dynamic color (OSC 10/11/12).
func (s *Screen) dynamicColor(code int) Color {
	switch code {
	case 10:
		return s.defaultFG
	case 11:
		return s.defaultBG
	default:
		return s.defaultCursor
	}
}

// setDynamicColor replaces a dynamic color (OSC 10/11/12).
func (s *Screen) setDynamicColor(code int, c Color) {
	switch code {
	case 10:
		s.defaultFG = c
		s.defaultFGSet = true
	case 11:
		s.defaultBG = c
		s.defaultBGSet = true
	default:
		s.defaultCursor = c
		s.defaultCursorSet = true
	}
}

// oscTitleText decodes and sanitizes a title value that follows the command's
// semicolon. XTSMTITLE can switch title updates to a hex encoding, in which
// case the payload is decoded first.
func (s *Screen) oscTitleText(text string) string {
	if s.titleSetHex {
		if decoded, err := hex.DecodeString(strings.TrimSpace(text)); err == nil {
			return oscSanitize(string(decoded))
		}
	}
	return oscSanitize(text)
}

// oscDispatch handles one OSC payload. The payload excludes the "OSC" prefix
// and the terminator; the parser has already bounded its size.
func (s *Screen) oscDispatch(payload []byte) {
	s.finalizePlaceholder()
	if len(payload) == 0 {
		return
	}
	// Parse the numeric command and keep the remainder as a byte slice. The
	// common single-value commands (titles, cwd, notifications) never split
	// the payload, so a title flood costs one string instead of a part slice
	// plus a re-join.
	semi := bytes.IndexByte(payload, ';')
	codeBytes := payload
	var rest []byte
	if semi >= 0 {
		codeBytes = payload[:semi]
		rest = payload[semi+1:]
	}
	code, err := strconv.Atoi(string(codeBytes))
	if err != nil {
		return
	}
	if rest != nil {
		switch code {
		case 0:
			title := s.oscTitleText(string(rest))
			s.title = title
			s.iconTitle = title
			s.emit(Event{Kind: EventTitle, Text: title})
			return
		case 1:
			title := s.oscTitleText(string(rest))
			s.iconTitle = title
			s.emit(Event{Kind: EventIconTitle, Text: title})
			return
		case 2:
			title := s.oscTitleText(string(rest))
			s.title = title
			s.emit(Event{Kind: EventTitle, Text: title})
			return
		case 7:
			// OSC 7 is display/integration data, not a privileged path. Strip
			// controls and cap it like other untrusted presentation strings.
			uri := oscSanitize(string(rest))
			s.cwd = uri
			s.emit(Event{Kind: EventCWD, Text: uri})
			return
		case 9:
			body := oscSanitize(string(rest))
			s.emit(Event{Kind: EventNotification, Body: body})
			return
		case 7501:
			s.programStatus(rest)
			return
		}
	}

	parts := strings.SplitN(string(payload), ";", oscMaxParts)

	switch code {
	case 4:
		// Repeated index/spec pairs: OSC 4;i;spec[;i;spec]...
		// Indices 256+ address xterm's special colors.
		for i := 1; i+1 < len(parts); i += 2 {
			idx, ok := oscParseInt(parts[i])
			if !ok {
				continue
			}
			spec := parts[i+1]
			switch {
			case idx >= 0 && idx < 256:
				if spec == "?" {
					s.replyf("\x1b]4;%d;%s\x1b\\", idx, formatColorSpec(s.palette.Get(uint8(idx))))
					continue
				}
				if c, ok := parseColorSpec(spec); ok {
					s.palette.Set(uint8(idx), c)
					s.paletteSet[idx] = true
					s.markAllDirty()
				}
			case idx >= 256 && idx < 256+len(s.special):
				si := idx - 256
				if spec == "?" {
					s.replyf("\x1b]4;%d;%s\x1b\\", idx, formatColorSpec(s.SpecialColor(si)))
					continue
				}
				if c, ok := parseColorSpec(spec); ok {
					s.SetSpecialColor(si, c)
				}
			}
		}

	case 5:
		// Xterm special colors: OSC 5;index;spec[;index;spec]...
		for i := 1; i+1 < len(parts); i += 2 {
			idx, ok := oscParseInt(parts[i])
			if !ok || idx < 0 || idx >= len(s.special) {
				continue
			}
			spec := parts[i+1]
			if spec == "?" {
				s.replyf("\x1b]5;%d;%s\x1b\\", idx, formatColorSpec(s.SpecialColor(idx)))
				continue
			}
			if c, ok := parseColorSpec(spec); ok {
				s.SetSpecialColor(idx, c)
			}
		}

	case 8:
		if len(parts) < 2 {
			return
		}
		params := parts[1]
		uri := oscJoin(parts, 2)
		if uri == "" {
			s.currentLink = 0
		} else {
			s.currentLink = s.links.intern(Hyperlink{Params: params, URI: uri})
		}

	case 10, 11, 12:
		// One spec per code: OSC 10;fg;bg;cursor uses the same command
		// for the three dynamic colors, advancing with each spec.
		for i := 1; i < len(parts); i++ {
			target := code + (i - 1)
			if target > 12 {
				break
			}
			spec := parts[i]
			cur := s.dynamicColor(target)
			if spec == "?" {
				s.replyf("\x1b]%d;%s\x1b\\", target, formatColorSpec(cur))
				continue
			}
			c, ok := parseColorSpec(spec)
			if !ok {
				continue
			}
			s.setDynamicColor(target, c)
			s.markAllDirty()
		}

	case 22:
		// OSC 22;Pt sets the mouse pointer shape. Pt is a small name, not a
		// path or URI; sanitize it and let the application map it to a cursor.
		shape := ""
		if len(parts) > 1 {
			shape = oscSanitize(parts[1])
		}
		if shape == "?" {
			return
		}
		s.emit(Event{Kind: EventPointerShape, Text: shape})

	case 50:
		// OSC 50;Pt selects a font. The core only reports it: applying a font
		// is a policy decision and is opt-in in the UI.
		if len(parts) < 2 {
			return
		}
		font := oscSanitize(parts[1])
		if font == "?" {
			return
		}
		s.emit(Event{Kind: EventFont, Text: font})

	case 52:
		if len(parts) < 3 {
			return
		}
		selection := parts[1]
		if !oscValidSelection(selection) {
			return
		}
		if parts[2] == "?" {
			// Reads are denied; surface the request without replying.
			s.emit(Event{Kind: EventClipboard, Selection: selection, Query: true})
			return
		}
		if len(payload) > oscMaxClipboard {
			return
		}
		s.emit(Event{
			Kind:      EventClipboard,
			Selection: selection,
			Data:      oscJoin(parts, 2),
		})

	case 104:
		indices := 0
		for _, part := range parts[1:] {
			if part == "" {
				continue
			}
			indices++
			idx, ok := oscParseIndex(part)
			if !ok {
				continue
			}
			s.ResetPaletteColor(idx)
		}
		if indices == 0 {
			s.ResetPalette()
		}
		s.markAllDirty()

	case 105:
		var indices []int
		for _, part := range parts[1:] {
			if part == "" {
				continue
			}
			if idx, ok := oscParseInt(part); ok {
				indices = append(indices, idx)
			}
		}
		s.ResetSpecialColors(indices)

	case 110:
		s.defaultFG = s.initialFG
		s.defaultFGSet = false
		s.markAllDirty()

	case 111:
		s.defaultBG = s.initialBG
		s.defaultBGSet = false
		s.markAllDirty()

	case 112:
		s.defaultCursor = s.initialCursor
		s.defaultCursorSet = false
		s.markAllDirty()

	case 133:
		s.oscShellIntegration(parts)

	case 777:
		if len(parts) < 4 || parts[1] != "notify" {
			return
		}
		title := oscSanitize(parts[2])
		body := oscSanitize(oscJoin(parts, 3))
		s.emit(Event{Kind: EventNotification, Title: title, Body: body})

	case 1337:
		s.oscITerm(parts)
	}
}

// oscShellIntegration implements OSC 133 prompt marks.
func (s *Screen) oscShellIntegration(parts []string) {
	if len(parts) < 2 || len(parts[1]) != 1 {
		return
	}
	kind := parts[1][0]
	g := s.grid()
	y := s.cursor.y
	validRow := y >= 0 && y < len(g.lines)

	switch kind {
	case 'A':
		// A new shell prompt ages out in-flight program status.
		s.programStatusPrompt()
		if validRow {
			g.lines[y].Prompt |= PromptStart
		}
		s.emit(Event{Kind: EventPrompt, PromptKind: kind, ExitCode: -1})
		return
	case 'B', 'C':
		if validRow {
			if kind == 'B' {
				g.lines[y].Prompt |= CommandStart
			} else {
				g.lines[y].Prompt |= OutputStart
			}
		}
		s.emit(Event{Kind: EventPrompt, PromptKind: kind, ExitCode: -1})

	case 'D':
		code := -1
		if len(parts) >= 3 {
			if n, err := strconv.Atoi(parts[2]); err == nil {
				code = n
			}
		}
		if validRow {
			g.lines[y].ExitCode = code
		}
		s.emit(Event{Kind: EventPrompt, PromptKind: 'D', ExitCode: code})
	}
}

// oscJoin joins parts[from:] with semicolons. Rejoining preserves semicolons
// that are part of a title, URI, base64 payload or notification body.
func oscJoin(parts []string, from int) string {
	if from < 0 {
		from = 0
	}
	if from >= len(parts) {
		return ""
	}
	return strings.Join(parts[from:], ";")
}

// oscSanitize strips control characters (C0, DEL and C1) and bidirectional
// formatting controls, and caps the result at oscMaxTitleRunes runes. It
// mirrors internal/policy.SanitizeText for the display text the core owns.
func oscSanitize(s string) string {
	var b strings.Builder
	capHint := len(s)
	if capHint > oscMaxTitleRunes*4 {
		capHint = oscMaxTitleRunes * 4
	}
	b.Grow(capHint)

	n := 0
	for _, r := range s {
		if isUnsafeOSCRune(r) {
			continue
		}
		if n >= oscMaxTitleRunes {
			break
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

// isUnsafeOSCRune reports whether r must be stripped from displayed OSC text.
func isUnsafeOSCRune(r rune) bool {
	if unicode.IsControl(r) {
		return true
	}
	switch r {
	case 0x061c, // ARABIC LETTER MARK
		0x200e, // LEFT-TO-RIGHT MARK
		0x200f, // RIGHT-TO-LEFT MARK
		0x202a, // LEFT-TO-RIGHT EMBEDDING
		0x202b, // RIGHT-TO-LEFT EMBEDDING
		0x202c, // POP DIRECTIONAL FORMATTING
		0x202d, // LEFT-TO-RIGHT OVERRIDE
		0x202e, // RIGHT-TO-LEFT OVERRIDE
		0x2066, // LEFT-TO-RIGHT ISOLATE
		0x2067, // RIGHT-TO-LEFT ISOLATE
		0x2068, // FIRST STRONG ISOLATE
		0x2069: // POP DIRECTIONAL ISOLATE
		return true
	}
	return false
}

// oscParseIndex parses a decimal palette index in the range 0..255.
func oscParseIndex(s string) (uint8, bool) {
	n, ok := oscParseInt(s)
	if !ok || n > 255 {
		return 0, false
	}
	return uint8(n), true
}

// oscParseInt parses a non-negative decimal parameter with a sanity cap.
func oscParseInt(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || n > 1<<20 {
		return 0, false
	}
	return n, true
}

// oscValidSelection reports whether s is an OSC 52 selection name.
func oscValidSelection(s string) bool {
	if len(s) != 1 {
		return false
	}
	switch s[0] {
	case 'c', 'p', 's', '0', '1', '2', '3', '4', '5', '6', '7':
		return true
	}
	return false
}
