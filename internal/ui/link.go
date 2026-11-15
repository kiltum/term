package ui

import (
	"github.com/kiltum/term/internal/policy"
	"github.com/kiltum/term/vt"
)

// linkAt returns the OSC 8 target at a viewport cell. The viewport may be
// scrolled back; document rows are mapped through the current offset.
func (a *appState) linkAt(x, y int) (string, bool) {
	var (
		uri string
		ok  bool
	)
	a.sess.WithScreen(func(sc *vt.Screen) {
		row := sc.ScrollbackLen() - a.scrollOffset + y
		uri, ok = linkAtDocument(sc, row, x)
	})
	return uri, ok
}

// linkAtDocument resolves a hyperlink at an absolute document row and column.
func linkAtDocument(sc *vt.Screen, row, col int) (string, bool) {
	sb := sc.ScrollbackLen()
	var cells []vt.Cell
	switch {
	case row < 0:
		return "", false
	case row < sb:
		cells = sc.ScrollbackRow(row)
	default:
		cells = sc.Row(row - sb)
	}
	if col < 0 || col >= len(cells) {
		return "", false
	}
	// A click on the continuation half of a wide cell belongs to its base.
	if cells[col].Width == 0 && col > 0 {
		col--
	}
	link, ok := sc.Hyperlink(cells[col].Link)
	if !ok || link.URI == "" {
		return "", false
	}
	return link.URI, true
}

// requestOpenURL confirms and opens a hyperlink. Confirmation shows the full
// URI so display text cannot disguise the destination.
func (a *appState) requestOpenURL(url string) {
	if a.confirmBusy || a.hasPendingOpenURL {
		return
	}
	uri := policy.SanitizeText(url, 2048)
	if uri == "" {
		return
	}
	a.pendingOpenURL = url
	a.hasPendingOpenURL = true
	message := "Open this link?\n\n" + uri
	if !a.askConfirm(confirmOpenURL, a.opts.SessionLabel+" — open link", message) {
		a.pendingOpenURL = ""
		a.hasPendingOpenURL = false
	}
}
