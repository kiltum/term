package ui

import (
	"errors"
	"testing"
	"time"

	"gioui.org/io/pointer"

	termpolicy "github.com/kiltum/term/internal/policy"
	"github.com/kiltum/term/vt"
)

func TestPointerCursorNames(t *testing.T) {
	tests := map[string]pointer.Cursor{
		"":              pointer.CursorDefault,
		"default":       pointer.CursorDefault,
		"text":          pointer.CursorText,
		"xterm":         pointer.CursorText,
		"vertical-text": pointer.CursorVerticalText,
		"pointer":       pointer.CursorPointer,
		"hand":          pointer.CursorPointer,
		"crosshair":     pointer.CursorCrosshair,
		"move":          pointer.CursorAllScroll,
		"col-resize":    pointer.CursorEastWestResize,
		"row-resize":    pointer.CursorNorthSouthResize,
		"nwse-resize":   pointer.CursorNorthWestSouthEastResize,
		"grab":          pointer.CursorGrab,
		"grabbing":      pointer.CursorGrabbing,
		"not-allowed":   pointer.CursorNotAllowed,
		"wait":          pointer.CursorWait,
		"progress":      pointer.CursorProgress,
		"none":          pointer.CursorNone,
		"bogus":         pointer.CursorDefault,
	}
	for name, want := range tests {
		if got := pointerCursor(name); got != want {
			t.Errorf("pointerCursor(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestPointerShapeEventUpdatesPane(t *testing.T) {
	a := testApp()
	p := &paneState{}
	a.handleEvents(p, []vt.Event{{Kind: vt.EventPointerShape, Text: "hand"}})
	if p.pointerShape != "hand" {
		t.Fatalf("pointer shape = %q", p.pointerShape)
	}
	a.handleEvents(p, []vt.Event{{Kind: vt.EventPointerShape, Text: ""}})
	if p.pointerShape != "" {
		t.Fatalf("pointer shape after reset = %q", p.pointerShape)
	}
	// A nil pane (no events should reach this in practice) is harmless.
	a.handleEvents(nil, []vt.Event{{Kind: vt.EventPointerShape, Text: "wait"}})
}

func TestApplyOSCFontPolicy(t *testing.T) {
	a := testApp()
	p := &paneState{renderPx: 16}
	calls := 0
	a.opts.ResolveFont = func(family string) ([]byte, int, error) {
		calls++
		if family == "missing" {
			return nil, 0, errors.New("not installed")
		}
		return []byte{1, 2, 3}, 2, nil
	}

	// Off by default.
	a.handleEvents(p, []vt.Event{{Kind: vt.EventFont, Text: "Menlo"}})
	if p.fontSet || calls != 0 {
		t.Fatalf("OSC 50 applied without opt-in: fontSet=%v calls=%d", p.fontSet, calls)
	}

	a.opts.AllowOSCFont = true
	a.fontLimiter = termpolicy.NewRateLimiter(10, time.Second, nil)
	a.handleEvents(p, []vt.Event{{Kind: vt.EventFont, Text: "Menlo"}})
	if !p.fontSet || p.fontFamily != "Menlo" || p.fontIndex != 2 || len(p.fontData) != 3 {
		t.Fatalf("font not applied: %+v", p)
	}
	if p.renderPx != 0 {
		t.Fatal("font change did not request a renderer rebuild")
	}

	// A missing family leaves the previous font in place.
	beforeFamily, beforeIndex := p.fontFamily, p.fontIndex
	a.handleEvents(p, []vt.Event{{Kind: vt.EventFont, Text: "missing"}})
	if !p.fontSet || p.fontFamily != beforeFamily || p.fontIndex != beforeIndex {
		t.Fatalf("failed resolution changed the pane: %+v", *p)
	}

	// An empty name restores the window default.
	a.handleEvents(p, []vt.Event{{Kind: vt.EventFont, Text: ""}})
	if p.fontSet || p.fontFamily != "" || p.fontData != nil || p.fontIndex != 0 {
		t.Fatalf("font was not reset: %+v", p)
	}
}
