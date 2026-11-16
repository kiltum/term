package vt

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestModeTableStructure checks the invariants the lookup helpers rely on: one
// entry per (private, id) pair, a report path for every entry, and report-only
// modes that fit the shared store.
func TestModeTableStructure(t *testing.T) {
	seen := make(map[modeKey]string, len(modeTable))
	for _, e := range modeTable {
		if other, ok := seen[e.key]; ok {
			t.Errorf("mode %v registered twice: %q and %q", e.key, other, e.name)
		}
		seen[e.key] = e.name
		if e.fixed != 0 && e.get != nil {
			t.Errorf("%s: fixed state and get are mutually exclusive", e.name)
		}
		if e.fixed == 0 && e.get == nil && (e.key.id < 0 || e.key.id >= reportModeLimit) {
			t.Errorf("%s: report-only mode id %d outside the shared store", e.name, e.key.id)
		}
		if lookupMode(e.key.private, e.key.id) != &modeTable[indexOfMode(e.key)] {
			t.Errorf("%s: lookupMode returned the wrong entry", e.name)
		}
	}
	if len(seen) == 0 {
		t.Fatal("modeTable is empty")
	}
}

// indexOfMode is a small helper so TestModeTableStructure can compare entry
// pointers without assuming table order.
func indexOfMode(k modeKey) int {
	for i := range modeTable {
		if modeTable[i].key == k {
			return i
		}
	}
	return -1
}

// TestModeTableSetReportReset drives every table entry through set, report and
// reset. It proves that each recognized mode has a coherent report path and
// that no entry panics, including the modes with resize, alt-screen, cursor and
// damage side effects.
func TestModeTableSetReportReset(t *testing.T) {
	for _, e := range modeTable {
		t.Run(e.name, func(t *testing.T) {
			s := New(80, 24)
			// DECCOLM is gated by Allow80To132 in the same table.
			if e.key == (modeKey{true, 3}) {
				s.setMode(true, 40, true)
			}
			s.setMode(e.key.private, e.key.id, true)
			wantSet := ModeSet
			if e.fixed != 0 {
				wantSet = e.fixed
			}
			if got := s.modeState(e.key.private, e.key.id); got != wantSet {
				t.Fatalf("after set: state = %d, want %d", got, wantSet)
			}

			s.setMode(e.key.private, e.key.id, false)
			wantReset := ModeReset
			if e.fixed != 0 {
				wantReset = e.fixed
			}
			if got := s.modeState(e.key.private, e.key.id); got != wantReset {
				t.Fatalf("after reset: state = %d, want %d", got, wantReset)
			}
		})
	}
}

// TestModeTableSaveRestore exercises XTSAVE/XTRESTORE for every saveable DEC
// private mode. Dynamic modes must come back set; fixed one-shot/report-only
// modes must be recorded without panicking.
func TestModeTableSaveRestore(t *testing.T) {
	for _, e := range modeTable {
		if e.key.private == false || !e.saveable {
			continue
		}
		t.Run(e.name, func(t *testing.T) {
			s := New(80, 24)
			if e.key == (modeKey{true, 3}) {
				s.setMode(true, 40, true)
			}
			s.setMode(true, e.key.id, true)
			s.xtermSaveMode(e.key.id)
			if _, ok := s.savedModes[e.key.id]; !ok {
				t.Fatalf("XTSAVE did not record mode %d", e.key.id)
			}
			s.setMode(true, e.key.id, false)
			s.xtermRestoreMode(e.key.id)
			if e.fixed == 0 {
				if got := s.modeState(true, e.key.id); got != ModeSet {
					t.Fatalf("after restore: state = %d, want %d", got, ModeSet)
				}
			}
		})
	}
}

// TestModeTableUnknownModes checks the unchanged fallback: an unrecognized mode
// is accepted and discarded, reports ModeNotRecognized and is not saved.
func TestModeTableUnknownModes(t *testing.T) {
	s := New(10, 3)
	for _, private := range []bool{false, true} {
		s.setMode(private, 9999, true)
		if got := s.modeState(private, 9999); got != ModeNotRecognized {
			t.Errorf("private=%v: state = %d, want ModeNotRecognized", private, got)
		}
	}
	s.xtermSaveMode(9999)
	if len(s.savedModes) != 0 {
		t.Errorf("XTSAVE recorded an unknown mode: %+v", s.savedModes)
	}
}

// TestModeTableCoversProtocolDoc checks that every mode listed in the DEC
// private and ANSI mode tables of docs/PROTOCOL.md is represented in modeTable,
// or named in the explicit ignore list below. This keeps the protocol contract
// and the semantic table from drifting apart.
func TestModeTableCoversProtocolDoc(t *testing.T) {
	data, err := os.ReadFile("../docs/PROTOCOL.md")
	if err != nil {
		t.Fatal(err)
	}
	// Modes the core deliberately does not implement, as before the table.
	ignored := map[modeKey]string{
		{true, 2048}: "INBAND-RESIZE is v2 and deliberately ignored",
	}
	sections := []struct {
		heading string
		private bool
	}{
		{"## DEC private modes", true},
		{"## ANSI modes", false},
	}
	lines := strings.Split(string(data), "\n")
	for _, sec := range sections {
		inSection := false
		rows := 0
		for _, line := range lines {
			if strings.HasPrefix(line, "## ") {
				inSection = strings.HasPrefix(line, sec.heading)
				continue
			}
			if !inSection || !strings.HasPrefix(line, "|") {
				continue
			}
			fields := strings.Split(line, "|")
			if len(fields) < 3 {
				continue
			}
			id, err := strconv.Atoi(strings.TrimSpace(fields[2]))
			if err != nil {
				continue // header or separator row
			}
			rows++
			key := modeKey{sec.private, id}
			if lookupMode(sec.private, id) == nil {
				if reason, ok := ignored[key]; !ok {
					t.Errorf("%s: mode %d is neither in modeTable nor deliberately ignored", sec.heading, id)
				} else {
					t.Logf("%s: mode %d ignored: %s", sec.heading, id, reason)
				}
			}
		}
		if rows == 0 {
			t.Errorf("parsed no mode rows under %q", sec.heading)
		}
	}
}
