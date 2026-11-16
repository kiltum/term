package ui

import (
	"testing"

	"gioui.org/layout"
	"gioui.org/op"

	"github.com/kiltum/term/internal/render"
	"github.com/kiltum/term/internal/selection"
	"github.com/kiltum/term/vt"
)

func TestDrawPaneHeadless(t *testing.T) {
	s := startExitedSession(t, `printf '\033]2;title\007hello\007\033[?1049h'`)
	r, err := render.NewWithOptions(render.Options{FontPx: 16})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.Resize(160, 64)
	p := &paneState{sess: s, rnd: r, rows: 4, cols: 20}
	p.searchMatches = []selection.Range{{
		Anchor: selection.Point{Row: 0, Col: 0},
		Focus:  selection.Point{Row: 0, Col: 2},
	}}
	p.searchTotal = 999 // a changed document invalidates the highlight

	a := testApp()
	sentinel := &paneState{}
	a.paneState = sentinel
	a.focused = false
	var ops op.Ops
	gtx := layout.Context{Ops: &ops}
	events := a.drawPane(gtx, p, false)

	if a.paneState != sentinel {
		t.Fatal("drawPane did not restore the active pane")
	}
	if p.title != "title" {
		t.Fatalf("pane title = %q", p.title)
	}
	if !p.lastAlt {
		t.Fatal("drawPane did not track the alternate-screen switch")
	}
	if p.searchMatches != nil {
		t.Fatal("stale search ranges survived a changed document")
	}
	var sawBell bool
	for _, ev := range events {
		if ev.Kind == vt.EventBell {
			sawBell = true
		}
	}
	if !sawBell {
		t.Fatalf("drawPane did not return queued events: %+v", events)
	}

	if got := a.drawPane(gtx, &paneState{sess: s}, false); got != nil {
		t.Fatalf("pane without a renderer drew events: %+v", got)
	}
	if got := a.drawPane(gtx, &paneState{rnd: r}, false); got != nil {
		t.Fatalf("pane without a session drew events: %+v", got)
	}
}
