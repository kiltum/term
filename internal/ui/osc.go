package ui

import (
	"log/slog"
	"strings"

	"gioui.org/io/pointer"
)

// pointerCursor maps an xterm/CSS pointer name to a Gio cursor. Unknown names
// fall back to the default, so terminal output can never select an arbitrary
// OS cursor object.
func pointerCursor(name string) pointer.Cursor {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "none":
		return pointer.CursorNone
	case "text", "ibeam", "xterm":
		return pointer.CursorText
	case "vertical-text":
		return pointer.CursorVerticalText
	case "pointer", "hand", "hand1", "hand2", "help":
		return pointer.CursorPointer
	case "crosshair", "cross", "cell":
		return pointer.CursorCrosshair
	case "move", "all-scroll", "fleur":
		return pointer.CursorAllScroll
	case "col-resize", "col", "ew-resize":
		return pointer.CursorEastWestResize
	case "row-resize", "row", "ns-resize":
		return pointer.CursorNorthSouthResize
	case "e-resize":
		return pointer.CursorEastResize
	case "w-resize":
		return pointer.CursorWestResize
	case "n-resize":
		return pointer.CursorNorthResize
	case "s-resize":
		return pointer.CursorSouthResize
	case "ne-resize":
		return pointer.CursorNorthEastResize
	case "nw-resize":
		return pointer.CursorNorthWestResize
	case "se-resize":
		return pointer.CursorSouthEastResize
	case "sw-resize":
		return pointer.CursorSouthWestResize
	case "nesw-resize":
		return pointer.CursorNorthEastSouthWestResize
	case "nwse-resize":
		return pointer.CursorNorthWestSouthEastResize
	case "grab":
		return pointer.CursorGrab
	case "grabbing":
		return pointer.CursorGrabbing
	case "not-allowed", "no-drop":
		return pointer.CursorNotAllowed
	case "wait", "watch":
		return pointer.CursorWait
	case "progress":
		return pointer.CursorProgress
	default:
		return pointer.CursorDefault
	}
}

// applyOSCFont handles an OSC 50 font request. It is ignored unless the user
// opted in; otherwise terminal output could spoof the UI by changing the face.
// Applications name an installed family; the empty name restores the default.
func (a *appState) applyOSCFont(p *paneState, family string) {
	if !a.opts.AllowOSCFont || a.opts.ResolveFont == nil || p == nil {
		return
	}
	family = strings.TrimSpace(family)
	if strings.EqualFold(family, p.fontFamily) {
		return
	}
	if !a.fontLimiter.Allow() {
		slog.Debug("osc 50 font rate limited", "family", family)
		return
	}
	if family == "" || strings.EqualFold(family, "default") {
		p.fontSet = false
		p.fontData = nil
		p.fontIndex = 0
	} else {
		data, index, err := a.opts.ResolveFont(family)
		if err != nil {
			slog.Debug("osc 50 font", "family", family, "err", err)
			return
		}
		p.fontSet = true
		p.fontData = data
		p.fontIndex = index
	}
	p.fontFamily = family
	// Force ensureRenderer to rebuild with the new face; the next frame also
	// recomputes cell metrics, the grid and the PTY size.
	p.renderPx = 0
	p.viewportDirty = true
	if p.win != nil {
		p.win.Invalidate()
	}
}
