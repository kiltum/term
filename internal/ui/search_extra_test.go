package ui

import (
	"errors"
	"testing"

	"gioui.org/app"

	"github.com/kiltum/term/internal/platform"
	"github.com/kiltum/term/internal/selection"
)

func newSearchApp(t *testing.T) (*appState, *paneState) {
	t.Helper()
	s := startSession(t, `printf 'alpha\nbeta\nalpha needle\n'`, 20, 6)
	waitScreen(t, s, "needle")
	p := &paneState{sess: s, rows: 6, cols: 20}
	a := testApp()
	a.paneState = p
	a.sess = s
	a.tabs = []*tabState{newTabState(p)}
	a.searchPromptCh = make(chan searchPrompt, 1)
	a.searchResultCh = make(chan searchResult, 1)
	a.win = new(app.Window)
	return a, p
}

func TestStartSearchFindsMatches(t *testing.T) {
	a, _ := newSearchApp(t)
	a.startSearch("alpha")
	if a.searchQuery != "alpha" {
		t.Fatalf("searchQuery = %q", a.searchQuery)
	}
	if !a.viewportDirty {
		t.Fatal("startSearch did not request a repaint")
	}
	waitFor(t, "two alpha matches", func() bool {
		a.pollSearchResults()
		return len(a.searchMatches) == 2
	})
	if a.searchIndex != 0 {
		t.Fatalf("searchIndex = %d, want 0", a.searchIndex)
	}

	a.advanceSearch(1)
	if a.searchIndex != 1 {
		t.Fatalf("forward index = %d, want 1", a.searchIndex)
	}
	a.advanceSearch(1)
	if a.searchIndex != 0 {
		t.Fatalf("wrapped index = %d, want 0", a.searchIndex)
	}
	a.advanceSearch(-1)
	if a.searchIndex != 1 {
		t.Fatalf("backward index = %d, want 1", a.searchIndex)
	}

	a.clearSearch()
	if a.searchQuery != "" || a.searchMatches != nil || a.searchIndex != 0 ||
		a.searchTotal != 0 || a.searchSB != 0 {
		t.Fatalf("clearSearch left state: %+v", a)
	}
}

func TestStartSearchBlankQueryClears(t *testing.T) {
	a, _ := newSearchApp(t)
	a.searchQuery = "old"
	a.searchMatches = []selection.Range{{Anchor: selection.Point{}, Focus: selection.Point{Col: 1}}}
	a.startSearch("   ")
	if a.searchQuery != "" || a.searchMatches != nil {
		t.Fatalf("blank query did not clear: %+v", a)
	}
}

func TestAdvanceSearchWithoutMatches(*testing.T) {
	a := testApp()
	a.advanceSearch(1) // must not panic
}

func TestPollSearchResultsDiscardsStale(t *testing.T) {
	a, p := newSearchApp(t)
	a.searchQuery = "current"
	a.searchResultCh <- searchResult{
		pane:    &paneState{},
		query:   "current",
		matches: []selection.Range{{Anchor: selection.Point{}, Focus: selection.Point{Col: 1}}},
	}
	a.pollSearchResults()
	if a.searchMatches != nil {
		t.Fatal("result from another pane was applied")
	}

	a.searchResultCh <- searchResult{
		pane:    p,
		query:   "stale",
		matches: []selection.Range{{Anchor: selection.Point{}, Focus: selection.Point{Col: 1}}},
	}
	a.pollSearchResults()
	if a.searchMatches != nil {
		t.Fatal("result for an older query was applied")
	}

	matches := []selection.Range{{
		Anchor: selection.Point{Row: 2, Col: 0},
		Focus:  selection.Point{Row: 2, Col: 5},
	}}
	a.searchResultCh <- searchResult{pane: p, query: "current", matches: matches, total: 1, sb: 0}
	a.pollSearchResults()
	if len(a.searchMatches) != 1 || a.searchTotal != 1 {
		t.Fatalf("fresh result not applied: matches=%v total=%d", a.searchMatches, a.searchTotal)
	}
}

func TestOpenSearchPromptStartsSearch(t *testing.T) {
	a, _ := newSearchApp(t)
	a.promptText = func(string, string) (string, bool, error) { return "alpha", true, nil }
	a.openSearchPrompt()
	if !a.promptBusy {
		t.Fatal("openSearchPrompt did not mark the prompt busy")
	}
	waitFor(t, "prompt result", func() bool {
		a.pollSearchPrompt()
		return a.searchQuery == "alpha"
	})
	waitFor(t, "prompt search matches", func() bool {
		a.pollSearchResults()
		return len(a.searchMatches) == 2
	})
	if a.promptBusy {
		t.Fatal("promptBusy still set after the result was applied")
	}
}

func TestSearchPromptCancel(t *testing.T) {
	a, _ := newSearchApp(t)
	a.promptText = func(string, string) (string, bool, error) { return "", false, nil }
	a.openSearchPrompt()
	waitFor(t, "prompt cancel", func() bool {
		a.pollSearchPrompt()
		return !a.promptBusy
	})
	if a.searchQuery != "" {
		t.Fatalf("cancelled prompt started a search for %q", a.searchQuery)
	}
}

func TestSearchPromptUnsuitablePlatform(t *testing.T) {
	a, _ := newSearchApp(t)
	a.promptText = func(string, string) (string, bool, error) {
		return "", false, platform.ErrUnsupported
	}
	a.openSearchPrompt()
	waitFor(t, "unsupported prompt", func() bool {
		a.pollSearchPrompt()
		return !a.promptBusy
	})
	if a.searchQuery != "" {
		t.Fatalf("unsupported prompt started a search for %q", a.searchQuery)
	}
}

func TestSearchPromptBusyGuard(t *testing.T) {
	a := testApp()
	a.promptBusy = true
	calls := 0
	a.promptText = func(string, string) (string, bool, error) {
		calls++
		return "", false, errors.New("should not run")
	}
	a.openSearchPrompt()
	if calls != 0 {
		t.Fatal("openSearchPrompt ran while another prompt was busy")
	}
	if !a.promptBusy {
		t.Fatal("busy prompt was cleared by the guard")
	}
}
