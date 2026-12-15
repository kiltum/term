package vt

import (
	"encoding/base64"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Program status (OSC 7501) lets a program report what it is doing. The screen
// keeps a bounded record set per terminal; presentation is the application's
// decision. See docs/reference/osc-7501-program-status.md for the protocol and
// docs/adr/0018-program-status-and-attention.md for the ownership decision.

// ProgramState is one OSC 7501 state. The zero value is unknown.
type ProgramState uint8

// Program states. The numeric values are part of the event contract.
const (
	ProgramStateUnknown ProgramState = iota
	ProgramIdle
	ProgramWorking
	ProgramDone
	ProgramBlocked
	ProgramError
)

// String returns the protocol spelling of the state.
func (s ProgramState) String() string {
	switch s {
	case ProgramStateUnknown:
		return "unknown"
	case ProgramIdle:
		return "idle"
	case ProgramWorking:
		return "working"
	case ProgramDone:
		return "done"
	case ProgramBlocked:
		return "blocked"
	case ProgramError:
		return "error"
	default:
		return "unknown"
	}
}

// parseProgramState parses a protocol state name. "clear" is handled separately
// because it is a command, not a state.
func parseProgramState(v string) (ProgramState, bool) {
	switch v {
	case "idle":
		return ProgramIdle, true
	case "working":
		return ProgramWorking, true
	case "done":
		return ProgramDone, true
	case "blocked":
		return ProgramBlocked, true
	case "error":
		return ProgramError, true
	default:
		return ProgramStateUnknown, false
	}
}

// ProgramStatus is one applied OSC 7501 record or a removal event. The zero
// Progress means 0%; use ProgressUnset for an indeterminate record.
type ProgramStatus struct {
	// ID is the record path; empty is the root record.
	ID string
	// State is the current state. It is zero when Cleared is true.
	State ProgramState
	// Kind is the blocked reason: permission, question or auth. Empty
	// otherwise or when the value was unrecognized.
	Kind string
	// Progress is 0-100, or ProgressUnset when absent.
	Progress int
	// App is the stable program identifier.
	App string
	// Title and Msg are decoded UTF-8 text.
	Title string
	Msg   string
	// Cleared marks a removal event: the record at ID and every record below
	// it were removed. An empty ID removes every record on the terminal.
	Cleared bool
}

// ProgressUnset is the Progress value for an indeterminate record.
const ProgressUnset = -1

// OSC 7501 limits from the specification. They are hard caps on stored or
// processed data; a report that breaks one is discarded whole.
const (
	programMaxReport    = 4096
	programMaxKey       = 16
	programMaxMsgBytes  = 2732
	programMaxMsgRunes  = 2048
	programMaxTitleSize = 256
	programMaxTitleRune = 192
	programMaxApp       = 32
	programMaxID        = 128
	programMaxIDSegment = 32
	programMaxIDDepth   = 8
	programMaxRecords   = 256
)

// programRecord stores one record plus its LRU stamp.
type programRecord struct {
	status ProgramStatus
	used   uint64
}

// programStatus handles the body of OSC 7501: the feature-detection query or
// one report.
func (s *Screen) programStatus(body []byte) {
	if len(body)+9 > programMaxReport {
		return
	}
	if strings.TrimSpace(string(body)) == "?" {
		s.replyf("\x1b]7501;?:states=idle,working,done,blocked,error:kinds=permission,question,auth\x1b\\")
		return
	}
	st, ok := parseProgramReport(string(body))
	if !ok {
		return
	}
	s.applyProgramStatus(st)
}

// parseProgramReport parses and validates one report. Any violating value
// discards the whole report.
func parseProgramReport(body string) (ProgramStatus, bool) {
	var (
		progress = ProgressUnset
		haveID   bool
		id       string
		state    ProgramState
		hasState bool
		clearRec bool
		kind     string
		app      string
		title    string
		msg      string
	)
	for _, raw := range strings.Split(body, ":") {
		pair := strings.TrimSpace(raw)
		if pair == "" {
			continue
		}
		key, value, ok := strings.Cut(pair, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "" || len(key) > programMaxKey {
			return ProgramStatus{}, false
		}
		if !programKey(key) {
			continue
		}
		if !programValue(value) {
			if key == "id" {
				return ProgramStatus{}, false
			}
			continue
		}
		switch key {
		case "state":
			if value == "clear" {
				clearRec, hasState = true, true
				continue
			}
			state, hasState = parseProgramState(value)
			if !hasState {
				// An unknown future state must not degrade to idle.
				return ProgramStatus{}, false
			}
			clearRec = false
		case "id":
			haveID = true
			id = value
		case "kind":
			if value == "permission" || value == "question" || value == "auth" {
				kind = value
			}
		case "progress":
			n, err := strconv.Atoi(value)
			if err == nil && n >= 0 && n <= 100 {
				progress = n
			}
		case "app":
			if programApp(value) {
				app = value
			}
		case "title":
			decoded, ok := programText(value, programMaxTitleSize, programMaxTitleRune)
			if !ok {
				return ProgramStatus{}, false
			}
			title = decoded
		case "msg":
			decoded, ok := programText(value, programMaxMsgBytes, programMaxMsgRunes)
			if !ok {
				return ProgramStatus{}, false
			}
			msg = decoded
		}
	}
	if !hasState {
		return ProgramStatus{}, false
	}
	if haveID {
		// The root is addressed by an absent id only. An explicit empty id is
		// not a valid segment and must not fall back to the root, or malformed
		// reports could overwrite it.
		if id == "" || !programID(id) {
			return ProgramStatus{}, false
		}
	}
	if clearRec {
		return ProgramStatus{ID: strings.Clone(id), Cleared: true}, true
	}
	if !hasState || state == ProgramStateUnknown {
		return ProgramStatus{}, false
	}
	if state != ProgramBlocked {
		kind = ""
	}
	if state != ProgramWorking && state != ProgramBlocked {
		progress = ProgressUnset
	}
	return ProgramStatus{
		// ID and App are substrings of the report body; clone them so a stored
		// record does not pin the whole 4 KiB sequence.
		ID:       strings.Clone(id),
		State:    state,
		Kind:     kind,
		Progress: progress,
		App:      strings.Clone(app),
		Title:    title,
		Msg:      msg,
	}, true
}

// programKey reports whether key is a lowercase ASCII key.
func programKey(key string) bool {
	for i := 0; i < len(key); i++ {
		if key[i] < 'a' || key[i] > 'z' {
			return false
		}
	}
	return true
}

// programValue reports whether value uses the protocol's safe character set.
func programValue(value string) bool {
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '_' || c == '.' || c == ',' || c == '+' || c == '/' || c == '=' || c == '-':
		default:
			return false
		}
	}
	return true
}

// programApp validates an app identifier.
func programApp(app string) bool {
	if app == "" || len(app) > programMaxApp {
		return false
	}
	for i := 0; i < len(app); i++ {
		c := app[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '_' || c == '.' || c == '+' || c == '-':
		default:
			return false
		}
	}
	return true
}

// programID validates a record path.
func programID(id string) bool {
	if id == "" {
		return true
	}
	if len(id) > programMaxID {
		return false
	}
	segments := strings.Split(id, "/")
	if len(segments) > programMaxIDDepth {
		return false
	}
	for _, segment := range segments {
		if segment == "" || len(segment) > programMaxIDSegment {
			return false
		}
		for i := 0; i < len(segment); i++ {
			c := segment[i]
			switch {
			case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
			case c == '_' || c == '.' || c == '+' || c == '-':
			default:
				return false
			}
		}
	}
	return true
}

// programText decodes a base64 UTF-8 value and enforces the encoded and
// decoded limits. Control characters are refused as the specification
// requires; bidi formatting is stripped later by the display layer.
func programText(value string, maxEncoded, maxRunes int) (string, bool) {
	if len(value) > maxEncoded {
		return "", false
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(value, "="))
	if err != nil {
		if raw, err = base64.StdEncoding.DecodeString(value); err != nil {
			return "", false
		}
	}
	if !utf8.Valid(raw) {
		return "", false
	}
	if len(raw) > maxRunes || utf8.RuneCount(raw) > maxRunes {
		return "", false
	}
	for _, r := range string(raw) {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return "", false
		}
	}
	return string(raw), true
}

// applyProgramStatus stores or removes a record. The change is exposed through
// TakeProgramStatus rather than the per-report event queue, so a report flood
// cannot evict unrelated events or lose the final state.
func (s *Screen) applyProgramStatus(st ProgramStatus) {
	s.programDirty = true
	if st.Cleared {
		s.clearProgramRecords(st.ID)
		return
	}
	if s.program == nil {
		s.program = make(map[string]programRecord, 8)
	}
	s.programSeq++
	if len(s.program) >= programMaxRecords {
		if _, exists := s.program[st.ID]; !exists {
			s.evictProgramRecord()
		}
	}
	s.program[st.ID] = programRecord{status: st, used: s.programSeq}
}

// clearProgramRecords removes id and its descendants; an empty id removes
// every record.
func (s *Screen) clearProgramRecords(id string) {
	s.programDirty = true
	if len(s.program) == 0 {
		return
	}
	if id == "" {
		clear(s.program)
		return
	}
	prefix := id + "/"
	for key := range s.program {
		if key == id || strings.HasPrefix(key, prefix) {
			delete(s.program, key)
		}
	}
}

// evictProgramRecord removes the least recently updated record.
func (s *Screen) evictProgramRecord() (string, bool) {
	var (
		oldestKey  string
		oldestUsed uint64
	)
	first := true
	for key, rec := range s.program {
		if first || rec.used < oldestUsed {
			oldestKey, oldestUsed, first = key, rec.used, false
		}
	}
	if first {
		return "", false
	}
	delete(s.program, oldestKey)
	return oldestKey, true
}

// ProgramStatuses returns every record in stable id order, with app inherited
// from the nearest ancestor record that has one.
func (s *Screen) ProgramStatuses() []ProgramStatus {
	if len(s.program) == 0 {
		return nil
	}
	out := make([]ProgramStatus, 0, len(s.program))
	for id, rec := range s.program {
		st := rec.status
		st.App = s.inheritedProgramApp(id)
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ProgramStatus returns one record with its inherited app.
func (s *Screen) ProgramStatus(id string) (ProgramStatus, bool) {
	rec, ok := s.program[id]
	if !ok {
		return ProgramStatus{}, false
	}
	st := rec.status
	st.App = s.inheritedProgramApp(id)
	return st, true
}

// inheritedProgramApp walks ancestors from the nearest to the root.
func (s *Screen) inheritedProgramApp(id string) string {
	for {
		if rec, ok := s.program[id]; ok && rec.status.App != "" {
			return rec.status.App
		}
		slash := strings.LastIndexByte(id, '/')
		if slash < 0 {
			if id == "" {
				return ""
			}
			id = ""
			continue
		}
		id = id[:slash]
	}
}

// programStatusPrompt implements the shell-prompt lifetime rule: a new prompt
// (OSC 133 A) drops working and blocked records. Done and error survive.
func (s *Screen) programStatusPrompt() {
	s.dropProgramRecords(func(st ProgramStatus) bool {
		return st.State == ProgramWorking || st.State == ProgramBlocked
	})
}

// ProgramStatusProcessExit implements the process-exit lifetime rule: drop
// working and blocked records. Done, error and idle remain for the user.
func (s *Screen) ProgramStatusProcessExit() {
	s.dropProgramRecords(func(st ProgramStatus) bool {
		return st.State == ProgramWorking || st.State == ProgramBlocked
	})
}

// dropProgramRecords removes matching records and emits one clear event per
// removed id, in stable order, so clients converge.
func (s *Screen) dropProgramRecords(match func(ProgramStatus) bool) {
	if len(s.program) == 0 {
		return
	}
	var ids []string
	for id, rec := range s.program {
		if match(rec.status) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return
	}
	s.programDirty = true
	sort.Strings(ids)
	for _, id := range ids {
		delete(s.program, id)
	}
}

// resetProgramStatus implements RIS: every record is removed. DECSTR does not
// call this.
func (s *Screen) resetProgramStatus() {
	if len(s.program) == 0 {
		return
	}
	clear(s.program)
	s.programSeq = 0
	s.programDirty = true
}

// TakeProgramStatus returns the current record set when it changed since the
// last call and clears the dirty flag. The caller must hold the screen lock
// (worker code reaches it through session.WithScreen).
func (s *Screen) TakeProgramStatus() ([]ProgramStatus, bool) {
	if !s.programDirty {
		return nil, false
	}
	s.programDirty = false
	return s.ProgramStatuses(), true
}
