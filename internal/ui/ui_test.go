package ui

import (
	"testing"

	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
)

// TestKeyFiltersRouteInput proves the focus/filter setup used by the window:
// without a focused tag Gio drops key.EditEvent and command keys, which is what
// made typing appear dead in the first M2 build.
func TestKeyFiltersRouteInput(t *testing.T) {
	var router input.Router
	src := router.Source()
	tag := new(int)
	filters := inputFilters(tag)

	// Frame 1: register the tag, input hint and focus request.
	var ops op.Ops
	gtx := layout.Context{Ops: &ops, Source: src}
	event.Op(&ops, tag)
	key.InputHintOp{Tag: tag, Hint: key.HintAny}.Add(&ops)
	gtx.Execute(key.FocusCmd{Tag: tag})
	// The FocusFilter must be registered with the router during the same frame
	// that requests focus; Router.Frame clears focus for non-focusable tags.
	for {
		if _, ok := gtx.Event(filters...); !ok {
			break
		}
	}
	router.Frame(&ops)
	router.Queue(
		key.EditEvent{Text: "abc"},
		key.Event{Name: key.NameReturn, State: key.Press},
		key.Event{Name: "A", State: key.Press},
		key.Event{Name: key.NameTab, State: key.Press, Modifiers: key.ModShift},
	)

	var gotEdit bool
	gotKeys := map[key.Name]bool{}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		t.Logf("event: %#v", ev)
		switch ev := ev.(type) {
		case key.EditEvent:
			if ev.Text == "abc" {
				gotEdit = true
			}
		case key.Event:
			gotKeys[ev.Name] = true
		}
	}

	if !gotEdit {
		t.Fatal("key.EditEvent was not routed to the focused tag")
	}
	for _, name := range []key.Name{key.NameReturn, "A", key.NameTab} {
		if !gotKeys[name] {
			t.Errorf("key %q was not routed to the focused tag", name)
		}
	}
}
