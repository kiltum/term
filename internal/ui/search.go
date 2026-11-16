package ui

import (
	"errors"
	"log/slog"
	"strings"

	"github.com/kiltum/term/internal/platform"
	"github.com/kiltum/term/internal/search"
	"github.com/kiltum/term/internal/selection"
	"github.com/kiltum/term/vt"
)

type searchPrompt struct {
	text string
	ok   bool
}

// searchResult carries an off-frame scan back to the event loop. query
// identifies the request so a slow scan for an older query is discarded.
type searchResult struct {
	pane    *paneState
	query   string
	matches []selection.Range
	total   int
	sb      int
}

func (a *appState) clearSearch() {
	a.searchQuery = ""
	a.searchMatches = nil
	a.searchIndex = 0
	a.searchTotal = 0
	a.searchSB = 0
}

func (a *appState) openSearchPrompt() {
	if a.promptBusy {
		return
	}
	a.promptBusy = true
	go func() {
		text, ok, err := a.promptText("term — search", "Find in scrollback:")
		if err != nil {
			slog.Debug("search prompt", "err", err)
			if errors.Is(err, platform.ErrUnsupported) && a.unsupportedLogged.CompareAndSwap(false, true) {
				slog.Warn("the search prompt is not available on this platform")
			}
		}
		select {
		case a.searchPromptCh <- searchPrompt{text: text, ok: err == nil && ok}:
		case <-a.closed:
			return
		}
		a.frameInvalidate()
	}()
}

func (a *appState) pollSearchPrompt() {
	for {
		select {
		case res := <-a.searchPromptCh:
			a.promptBusy = false
			if !res.ok || a.paneState == nil {
				continue
			}
			a.startSearch(res.text)
		default:
			return
		}
	}
}

// startSearch scans a snapshot of the document on a background goroutine so a
// large scrollback cannot stall a frame or hold the session lock for the whole
// scan. The result is applied by pollSearchResults.
func (a *appState) startSearch(query string) {
	if a.paneState == nil {
		return
	}
	if strings.TrimSpace(query) == "" {
		a.clearSearch()
		return
	}
	a.searchQuery = query
	a.searchMatches = nil
	a.searchIndex = 0
	a.viewportDirty = true
	pane := a.paneState
	sess := pane.sess
	// Options are owned by the event loop and a reload can rewrite them; copy
	// the case mode before handing the scan to a goroutine.
	caseMode := searchCase(a.opts.SearchCase)
	go func() {
		var (
			snap     vt.RenderSnapshot
			total    int
			sb       int
			startDoc int
		)
		sess.WithScreen(func(sc *vt.Screen) {
			sb = sc.ScrollbackLen()
			total = sc.ScrollbackTotal()
			_, screenRows := sc.Size()
			docRows := sb + screenRows
			if docRows > maxSearchSnapshotRows {
				startDoc = docRows - maxSearchSnapshotRows
			}
			// Copy the newest window of the retained document plus the visible
			// grid; the search model scans absolute document coordinates.
			sc.FillRenderSnapshot(&snap, sb-startDoc, docRows-startDoc)
		})
		matches := findMatchesSnapshot(&snap, query, caseMode, startDoc)
		select {
		case a.searchResultCh <- searchResult{pane: pane, query: query, matches: matches, total: total, sb: sb}:
			a.frameInvalidate()
		case <-a.closed:
		}
	}()
}

// pollSearchResults applies scans that finished since the last frame. A result
// for an older query (the user searched again) is discarded.
func (a *appState) pollSearchResults() {
	for {
		select {
		case res := <-a.searchResultCh:
			if res.pane != a.paneState || res.query != a.searchQuery {
				continue
			}
			a.searchMatches = res.matches
			a.searchIndex = 0
			a.searchTotal = res.total
			a.searchSB = res.sb
			if len(res.matches) > 0 {
				a.sess.WithScreen(func(sc *vt.Screen) { a.scrollToMatch(sc, 0) })
			}
			a.viewportDirty = true
			if a.win != nil {
				a.win.Invalidate()
			}
		default:
			return
		}
	}
}

// findMatches must be called under the session lock.
func (a *appState) findMatches(sc *vt.Screen, query string) []selection.Range {
	sel := a.selectionSource(sc)
	src := search.Source{
		Line:     sel.Line,
		CellText: sel.CellText,
		Wrapped:  func(row int) bool { return a.selectionWrapped(sc, row) },
	}
	return search.Find(src, query, search.Options{Case: searchCase(a.opts.SearchCase)})
}

// findMatchesSnapshot is findMatches over an immutable document copy. The copy
// may start at absolute row startDoc; returned ranges are shifted back to
// absolute document coordinates. It is safe to call without the session lock.
func findMatchesSnapshot(snap *vt.RenderSnapshot, query string, caseMode search.CaseMode, startDoc int) []selection.Range {
	src := search.Source{
		Line:     func(row int) []vt.Cell { return snap.DocumentRow(row + startDoc) },
		CellText: snap.CellText,
		Wrapped:  func(row int) bool { return snap.Wrapped(row + startDoc) },
	}
	matches := search.Find(src, query, search.Options{Case: caseMode})
	if startDoc != 0 {
		for i := range matches {
			matches[i].Anchor.Row += startDoc
			matches[i].Focus.Row += startDoc
		}
	}
	return matches
}

// searchCase maps the configured name to the search model's mode.
func searchCase(name string) search.CaseMode {
	switch name {
	case "sensitive":
		return search.CaseSensitive
	case "insensitive":
		return search.CaseInsensitive
	default:
		return search.SmartCase
	}
}

func (a *appState) advanceSearch(step int) {
	if len(a.searchMatches) == 0 {
		return
	}
	n := len(a.searchMatches)
	a.searchIndex = (a.searchIndex + step) % n
	if a.searchIndex < 0 {
		a.searchIndex += n
	}
	a.sess.WithScreen(func(sc *vt.Screen) { a.scrollToMatch(sc, a.searchIndex) })
}

// scrollToMatch moves the viewport so the match starts at the top of the view.
func (a *appState) scrollToMatch(sc *vt.Screen, i int) {
	if i < 0 || i >= len(a.searchMatches) {
		return
	}
	start, _ := a.searchMatches[i].Normalize()
	sb := sc.ScrollbackLen()
	offset := 0
	if start.Row < sb {
		offset = sb - start.Row
	}
	if offset < 0 {
		offset = 0
	}
	if offset > sb {
		offset = sb
	}
	a.scrollOffset = offset
	a.viewportDirty = true
}
