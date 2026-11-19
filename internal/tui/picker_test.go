package tui

import (
	"strings"
	"testing"

	"github.com/kiltum/term/internal/protocol"
)

func testSessions() []protocol.SessionSummary {
	return []protocol.SessionSummary{
		{ID: 1, Name: "alpha", Controllers: 0},
		{ID: 2, Name: "beta", Controllers: 1},
	}
}

func TestPickerStartsOnFirstFree(t *testing.T) {
	p := newPicker(testSessions(), nil, 80, 24)
	if p.index != 0 || p.selected() != 1 {
		t.Fatalf("picker index=%d selected=%d, want the free session", p.index, p.selected())
	}
	p.move(1)
	if p.selected() != 2 {
		t.Fatalf("move down selected %d", p.selected())
	}
	p.move(1) // wraps
	if p.selected() != 1 {
		t.Fatalf("wrap selected %d", p.selected())
	}
}

func TestPickerAllAttached(t *testing.T) {
	sessions := []protocol.SessionSummary{{ID: 1, Name: "a", Controllers: 1}}
	p := newPicker(sessions, nil, 80, 24)
	if p.index != 0 || p.selected() != 1 {
		t.Fatalf("all-attached picker index=%d", p.index)
	}
}

func TestPickerRenderAndKeys(t *testing.T) {
	p := newPicker(testSessions(), map[protocol.SessionID]protocol.SessionMeta{
		1: {Summary: testSessions()[0], Title: "shell", CWD: "/tmp"},
	}, 120, 24)
	out := string(p.render())
	for _, want := range []string{"choose a session", "#1", "alpha", "shell", "/tmp", "free", "#2", "beta", "attached", "Enter attach", "n new session"} {
		if !strings.Contains(out, want) {
			t.Fatalf("picker render missing %q: %q", want, out)
		}
	}

	// Down then Enter selects the second session.
	if _, _, done := p.key(item{kind: itemEvent, ev: keyEvent{key: keyDown}}); done {
		t.Fatal("down ended the picker")
	}
	act, sid, done := p.key(item{kind: itemEvent, ev: keyEvent{key: keyEnter}})
	if !done || act != pickAttach || sid != 2 {
		t.Fatalf("enter = act %d sid %d done %v", act, sid, done)
	}

	// n asks for a new session; q and Ctrl+Q quit; Esc quits.
	if act, _, done := p.key(item{kind: itemText, text: []byte("n")}); !done || act != pickNew {
		t.Fatalf("n = act %d done %v", act, done)
	}
	if act, _, done := p.key(item{kind: itemText, text: []byte("q")}); !done || act != pickQuit {
		t.Fatalf("q = act %d done %v", act, done)
	}
	if act, _, done := p.key(item{kind: itemEvent, ev: keyEvent{key: keyRune, rune: 'q', mods: modCtrl}}); !done || act != pickQuit {
		t.Fatalf("ctrl-q = act %d done %v", act, done)
	}
	if act, _, done := p.key(item{kind: itemEvent, ev: keyEvent{key: keyEscape}}); !done || act != pickQuit {
		t.Fatalf("esc = act %d done %v", act, done)
	}
}

func TestPickerTruncatesToWidth(t *testing.T) {
	p := newPicker(testSessions(), nil, 20, 24)
	for _, line := range strings.Split(string(p.render()), "\n") {
		line = strings.TrimPrefix(line, "\x1b[H")
		line = strings.TrimSuffix(strings.TrimSuffix(line, "\r"), "\x1b[K")
		if n := len([]rune(line)); n > 20 {
			t.Fatalf("line %q is %d runes, want <= 20", line, n)
		}
	}
	if !strings.Contains(string(p.render()), "#1") {
		t.Fatal("narrow render lost the session id")
	}
}
