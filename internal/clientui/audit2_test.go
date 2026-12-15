package clientui

import (
	"bytes"
	"image"
	"image/png"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"

	"github.com/kiltum/term/internal/platform"
	"github.com/kiltum/term/internal/presentation"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/selection"
	"github.com/kiltum/term/vt"
)

// TestSearchChordIgnoresRelease pins that a macOS Command chord release does
// not close or re-run an open find-bar action.
func TestSearchChordIgnoresRelease(t *testing.T) {
	st, p := searchTestState(t)
	p.mirror.ApplyFull(protocol.PaneSnapshot{
		State: protocol.PaneState{Cols: 20, Rows: 2},
		Rows:  []protocol.CellRow{{Index: 0, Cells: cells("needle needle")}},
	})
	st.toggleSearch()
	st.search.text = []rune("needle")
	st.runOverlaySearch()
	st.runKeyChord(layout.Context{}, platform.KeyChord{Name: "f", Super: true, Down: false})
	if st.search == nil {
		t.Fatal("Cmd+F release closed the find bar")
	}
	before := p.searchIndex
	st.runKeyChord(layout.Context{}, platform.KeyChord{Name: "g", Super: true, Down: false})
	if p.searchIndex != before {
		t.Fatalf("release moved search index from %d to %d", before, p.searchIndex)
	}
}

// TestPickerCommandQuitWorks pins that bound Command shortcuts are not
// swallowed while the picker owns plain keys.
func TestPickerCommandQuitWorks(t *testing.T) {
	st := newClientState(&fakeConn{}, presentation.Options{})
	st.picker = &pickerState{}
	quit := false
	st.quitAll = func() { quit = true }
	st.runKeyChord(layout.Context{}, platform.KeyChord{Name: "q", Super: true, Down: true})
	if !quit {
		t.Fatal("Cmd+Q did not reach quit while the picker was open")
	}
}

// TestSearchTimeoutFallsBackToScreen pins that a missing history reply does
// not leave the overlay stuck at 0/0 when the visible screen has matches.
func TestSearchTimeoutFallsBackToScreen(t *testing.T) {
	st, p := searchTestState(t)
	p.mirror.ApplyFull(protocol.PaneSnapshot{
		State: protocol.PaneState{Cols: 20, Rows: 2},
		Rows:  []protocol.CellRow{{Index: 0, Cells: cells("needle")}},
	})
	st.toggleSearch()
	st.search.text = []rune("needle")
	p.searchQuery = "needle"
	p.searchLoading = true
	p.searchTo = 4
	p.historyRequested = historyNone
	now := time.Now()
	p.searchDeadline = now.Add(-time.Second)
	st.pollSearchOverlay(layout.Context{Now: now, Ops: &op.Ops{}})
	if p.searchLoading {
		t.Fatal("timed-out search still loading")
	}
	if len(p.searchMatches) != 1 {
		t.Fatalf("fallback matches = %d, want 1", len(p.searchMatches))
	}
}

// TestSearchEditDropsStaleAsyncResult pins that editing the query cancels a
// running scan generation so its result cannot land during the debounce.
func TestSearchEditDropsStaleAsyncResult(t *testing.T) {
	st, p := searchTestState(t)
	st.toggleSearch()
	st.search.text = []rune("new")
	st.search.pending = false
	p.searchQuery = "old"
	p.searchGen = 7
	p.searchComputing = true
	st.searchEdited(layout.Context{})
	if p.searchComputing || p.searchGen == 7 {
		t.Fatalf("edit did not invalidate async search: computing=%t gen=%d", p.searchComputing, p.searchGen)
	}
	st.searchResultCh <- searchResult{pane: p, gen: 7, query: "old", matches: []selection.Range{{}}}
	st.pollSearchResults()
	if p.searchMatches != nil {
		t.Fatalf("stale result installed: %+v", p.searchMatches)
	}
}

// TestSearchEvictionReconcileIsDebounced pins that an eviction while output
// streams schedules one deferred restart instead of restarting synchronously.
func TestSearchEvictionReconcileIsDebounced(t *testing.T) {
	st, p := searchTestState(t)
	p.mirror.ApplyFull(protocol.PaneSnapshot{
		State: protocol.PaneState{Cols: 20, Rows: 2},
		Rows:  []protocol.CellRow{{Index: 0, Cells: cells("needle")}},
	})
	st.toggleSearch()
	st.search.text = []rune("needle")
	st.runOverlaySearch()
	st.search.pending = false
	p.resetHighlights()
	if p.searchMatches != nil {
		t.Fatal("reset did not drop stale matches")
	}
	if !st.search.pending {
		t.Fatal("eviction did not schedule a debounced search restart")
	}
	if p.searchLoading {
		t.Fatal("eviction restarted paging synchronously")
	}
}

// TestImageBudgetsAreShared pins that virtual and regular placements share the
// 32 placement cap, so filling one budget blocks the other.
func TestImageBudgetsAreShared(t *testing.T) {
	p := newPaneState(1, newClientState(&fakeConn{}, presentationOptions()).colors)
	for i := uint32(1); i <= maxImagePlacements; i++ {
		ev := rgbaEvent(vt.ImageVirtual)
		ev.ID, ev.PlacementID = i, 1
		p.handleImageEvent(ev)
	}
	if len(p.virtual) != maxImagePlacements {
		t.Fatalf("virtual placements = %d", len(p.virtual))
	}
	p.handleImageEvent(rgbaEvent(vt.ImagePut))
	if len(p.images) != 0 {
		t.Fatalf("regular placement bypassed shared cap: %d", len(p.images))
	}
}

// TestImageClaimUsesHeader pins that compressed image dimensions come from
// the payload header, not from untrusted event fields.
func TestImageClaimUsesHeader(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 10, 10))); err != nil {
		t.Fatal(err)
	}
	ev := &vt.ImageEvent{Format: "auto", Width: 1, Height: 1, Data: buf.Bytes()}
	claim, ok := imagePixelClaim(ev)
	if !ok || claim < 100 {
		t.Fatalf("claim = %d, ok = %t; want at least the real 100 pixels", claim, ok)
	}
}

// TestSearchQueryInactivePaneRejected pins that async results for a removed
// pane are ignored.
func TestSearchQueryInactivePaneRejected(t *testing.T) {
	st, p := searchTestState(t)
	p.searchQuery = "needle"
	p.searchGen = 1
	p.searchComputing = true
	st.panes = map[protocol.PaneID]*paneState{}
	st.searchResultCh <- searchResult{pane: p, gen: 1, query: "needle", matches: []selection.Range{{}}}
	st.pollSearchResults()
	if p.searchMatches != nil {
		t.Fatal("result for a detached pane was installed")
	}
}

// TestFindBarKeepsFocusOnKeyRelease pins that handleSearchKeyEvent ignores
// release events directly.
func TestFindBarKeepsFocusOnKeyRelease(t *testing.T) {
	st, _ := searchTestState(t)
	st.toggleSearch()
	st.search.text = []rune("x")
	st.handleSearchKeyEvent(layout.Context{}, key.Event{
		Name: "F", Modifiers: key.ModCommand, State: key.Release,
	})
	if st.search == nil {
		t.Fatal("release closed the find bar")
	}
}

func TestMaybeDoneHonorsKeepRunningAndQuit(t *testing.T) {
	m := &windowManager{done: make(chan struct{}), keepRunning: true}
	m.maybeDoneLocked()
	select {
	case <-m.done:
		t.Fatal("keep-running manager exited with no windows")
	default:
	}
	m.quitRequested = true
	m.maybeDoneLocked()
	select {
	case <-m.done:
	default:
		t.Fatal("quit did not close the manager done channel")
	}
}

func TestApplyReloadDropsStaleSequence(t *testing.T) {
	m := &windowManager{done: make(chan struct{}), keepRunning: true}
	older := presentation.Options{Title: "older"}
	newer := presentation.Options{Title: "newer"}
	m.reloadSeq.Store(2)
	m.applyReload(older, 1)
	if m.ui.Title != "" {
		t.Fatalf("stale reload applied: %q", m.ui.Title)
	}
	m.applyReload(newer, 2)
	if m.ui.Title != "newer" {
		t.Fatalf("current reload dropped: %q", m.ui.Title)
	}
}
