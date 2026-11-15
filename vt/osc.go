package vt

import (
	"strconv"
	"strings"
)

const (
	// oscMaxTitleRunes bounds sanitized titles and notification text.
	oscMaxTitleRunes = 1024
	// oscMaxClipboard bounds the payload accepted by OSC 52 writes.
	oscMaxClipboard = 100 << 10
)

// oscDispatch handles one OSC payload. The payload excludes the "OSC" prefix
// and the terminator; the parser has already bounded its size.
func (s *Screen) oscDispatch(payload []byte) {
	if len(payload) == 0 {
		return
	}
	parts := strings.Split(string(payload), ";")
	code, err := strconv.Atoi(parts[0])
	if err != nil {
		return
	}

	switch code {
	case 0:
		if len(parts) < 2 {
			return
		}
		title := oscSanitize(oscJoin(parts, 1))
		s.title = title
		s.iconTitle = title
		s.emit(Event{Kind: EventTitle, Text: title})

	case 1:
		if len(parts) < 2 {
			return
		}
		title := oscSanitize(oscJoin(parts, 1))
		s.iconTitle = title
		s.emit(Event{Kind: EventIconTitle, Text: title})

	case 2:
		if len(parts) < 2 {
			return
		}
		title := oscSanitize(oscJoin(parts, 1))
		s.title = title
		s.emit(Event{Kind: EventTitle, Text: title})

	case 4:
		// Repeated index/spec pairs: OSC 4;i;spec[;i;spec]...
		for i := 1; i+1 < len(parts); i += 2 {
			idx, ok := oscParseIndex(parts[i])
			if !ok {
				continue
			}
			spec := parts[i+1]
			if spec == "?" {
				s.replyf("\x1b]4;%d;%s\x1b\\", idx, formatColorSpec(s.palette.Get(idx)))
				continue
			}
			if c, ok := parseColorSpec(spec); ok {
				s.palette.Set(idx, c)
				s.markAllDirty()
			}
		}

	case 7:
		if len(parts) < 2 {
			return
		}
		uri := oscJoin(parts, 1)
		s.cwd = uri
		s.emit(Event{Kind: EventCWD, Text: uri})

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

	case 9:
		if len(parts) < 2 {
			return
		}
		body := oscSanitize(oscJoin(parts, 1))
		s.emit(Event{Kind: EventNotification, Body: body})

	case 10, 11, 12:
		if len(parts) < 2 {
			return
		}
		var cur Color
		switch code {
		case 10:
			cur = s.defaultFG
		case 11:
			cur = s.defaultBG
		case 12:
			cur = s.defaultCursor
		}
		spec := parts[1]
		if spec == "?" {
			s.replyf("\x1b]%d;%s\x1b\\", code, formatColorSpec(cur))
			return
		}
		c, ok := parseColorSpec(spec)
		if !ok {
			return
		}
		switch code {
		case 10:
			s.defaultFG = c
		case 11:
			s.defaultBG = c
		case 12:
			s.defaultCursor = c
		}
		s.markAllDirty()

	case 22, 50:
		// Pointer shape and font selection are v2; accept and ignore.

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
		def := DefaultPalette()
		if len(parts) == 1 {
			s.palette = def
			s.markAllDirty()
			return
		}
		changed := false
		for _, part := range parts[1:] {
			idx, ok := oscParseIndex(part)
			if !ok {
				continue
			}
			s.palette.Set(idx, def[idx])
			changed = true
		}
		if changed {
			s.markAllDirty()
		}

	case 110:
		s.defaultFG = RGBColor(0xe5, 0xe5, 0xe5)
		s.markAllDirty()

	case 111:
		s.defaultBG = RGBColor(0x1a, 0x1a, 0x1a)
		s.markAllDirty()

	case 112:
		s.defaultCursor = RGBColor(0xe5, 0xe5, 0xe5)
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
		// iTerm2 proprietary sequences are v2; accept and ignore.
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
	case 'A', 'B', 'C':
		if validRow {
			switch kind {
			case 'A':
				g.lines[y].Prompt |= PromptStart
			case 'B':
				g.lines[y].Prompt |= CommandStart
			case 'C':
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

// oscSanitize strips control bytes below 0x20 and DEL, and caps the result at
// oscMaxTitleRunes runes.
func oscSanitize(s string) string {
	var b strings.Builder
	capHint := len(s)
	if capHint > oscMaxTitleRunes*4 {
		capHint = oscMaxTitleRunes * 4
	}
	b.Grow(capHint)

	n := 0
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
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

// oscParseIndex parses a decimal palette index in the range 0..255.
func oscParseIndex(s string) (uint8, bool) {
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || n > 255 {
		return 0, false
	}
	return uint8(n), true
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
