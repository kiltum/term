package ui

import (
	"log/slog"

	"gioui.org/io/clipboard"
	"gioui.org/io/system"
	"gioui.org/layout"

	"github.com/kiltum/term/internal/keybind"
)

// runAction performs a configured window action. The caller consumes the key.
func (a *appState) runAction(gtx layout.Context, action keybind.Action) {
	switch action {
	case keybind.ActionCopy:
		a.copySelection(gtx)
	case keybind.ActionPaste:
		// The clipboard read and any confirmation resolve asynchronously;
		// remember which pane asked so the text does not land in whichever
		// pane happens to be focused later. A second paste while the first is
		// still in flight would overwrite that target, so ignore it.
		if a.pendingPastePane != nil || a.hasPendingPaste {
			slog.Debug("paste ignored: another paste is pending")
			return
		}
		a.pendingPastePane = a.paneState
		gtx.Execute(clipboard.ReadCmd{Tag: a.tag})
	case keybind.ActionSearch:
		a.openSearchPrompt()
	case keybind.ActionSearchNext:
		a.advanceSearch(1)
	case keybind.ActionSearchPrev:
		a.advanceSearch(-1)
	case keybind.ActionClearSearch:
		a.clearSearch()
		if a.win != nil {
			a.win.Invalidate()
		}
	case keybind.ActionNewWindow:
		if a.opts.NewWindow != nil {
			dir := a.currentDirectory()
			go a.opts.NewWindow(dir)
		}
	case keybind.ActionNewTab:
		a.newTab()
	case keybind.ActionCloseTab:
		a.closeActiveTab()
		a.closeWindowIfEmpty()
	case keybind.ActionNextTab:
		a.cycleTab(1)
	case keybind.ActionPrevTab:
		a.cycleTab(-1)
	case keybind.ActionSplitRight:
		a.splitActive(splitSideBySide)
	case keybind.ActionSplitDown:
		a.splitActive(splitStacked)
	case keybind.ActionClosePane:
		a.closeActivePane()
		a.closeWindowIfEmpty()
	case keybind.ActionNextPane:
		a.cyclePane(1)
	case keybind.ActionPrevPane:
		a.cyclePane(-1)
	case keybind.ActionFocusLeft:
		a.focusPaneDir(-1, 0)
	case keybind.ActionFocusRight:
		a.focusPaneDir(1, 0)
	case keybind.ActionFocusUp:
		a.focusPaneDir(0, -1)
	case keybind.ActionFocusDown:
		a.focusPaneDir(0, 1)
	case keybind.ActionCloseWindow:
		go a.win.Perform(system.ActionClose)
	case keybind.ActionQuit:
		if a.opts.Quit != nil {
			a.opts.Quit()
		} else {
			closeAllWindows()
		}
	case keybind.ActionScrollUp:
		a.scrollUp(1)
	case keybind.ActionScrollDown:
		a.scrollUp(-1)
	case keybind.ActionScrollPageUp:
		a.scrollUp(a.rows - 1)
	case keybind.ActionScrollPageDown:
		a.scrollUp(-(a.rows - 1))
	case keybind.ActionScrollTop:
		a.scrollUp(a.sess.ScrollbackLen())
	case keybind.ActionScrollBottom:
		a.scrollUp(-a.scrollOffset)
	case keybind.ActionFontIncrease:
		a.zoomFont(gtx.Sp(1))
	case keybind.ActionFontDecrease:
		a.zoomFont(-gtx.Sp(1))
	case keybind.ActionFontReset:
		if a.paneState != nil {
			a.fontZoom = 0
		}
		if a.win != nil {
			a.win.Invalidate()
		}
	case keybind.ActionReload:
		a.reload()
	case keybind.ActionNone:
	}
}

// zoomFont changes the focused pane's rendered font size by delta device
// pixels. Other panes keep their own sizes.
func (a *appState) zoomFont(delta int) {
	if a.paneState == nil {
		return
	}
	a.fontZoom += delta
	if a.win != nil {
		a.win.Invalidate()
	}
}

func (a *appState) scrollMultiplier() float32 {
	if a.opts.ScrollMultiplier > 0 {
		return float32(a.opts.ScrollMultiplier)
	}
	return 3
}

// scrollUp moves the viewport n lines toward older content.
func (a *appState) scrollUp(n int) {
	if n == 0 {
		return
	}
	maxOffset := a.sess.ScrollbackLen()
	next := a.scrollOffset + n
	if next < 0 {
		next = 0
	}
	if next > maxOffset {
		next = maxOffset
	}
	if next != a.scrollOffset {
		a.scrollOffset = next
		a.viewportDirty = true
		a.win.Invalidate()
	}
}
