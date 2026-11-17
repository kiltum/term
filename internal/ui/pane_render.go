package ui

import (
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"github.com/kiltum/term/internal/render"
	"github.com/kiltum/term/internal/selection"
	"github.com/kiltum/term/vt"
)

// drawPane copies one pane's screen under its session lock and draws it
// outside the lock. The caller has already sized the pane and its renderer.
// active marks the focused pane of the active tab; only that pane, when the
// window itself is focused, gets the configured blinking cursor. Every other
// pane draws a hollow cursor so focus stays visible with blinking off.
func (a *appState) drawPane(gtx layout.Context, p *paneState, active bool) []vt.Event {
	if p.rnd == nil || p.sess == nil {
		return nil
	}
	old := a.paneState
	a.paneState = p
	defer func() { a.paneState = old }()
	p.tickAnimations(gtx)

	var (
		events   []vt.Event
		damage   vt.Damage
		snap     *vt.RenderSnapshot
		drawView render.View
	)
	blinkOn := true
	viewRows := p.rnd.ViewportRows()
	p.sess.WithScreen(func(sc *vt.Screen) {
		// Image sizing and XTWINOPS pixel reports need the renderer's
		// device-pixel cell metrics.
		sc.SetCellSize(p.rnd.CellSize())
		sb := sc.ScrollbackLen()
		total := sc.ScrollbackTotal()
		if p.scrollOffset > 0 {
			// Keep the viewport anchored to the same text as output arrives.
			// Growth of the retained buffer and eviction from a full ring both
			// move the text, so account for both.
			var evicted int
			p.scrollOffset, evicted = anchorOffset(p.scrollOffset, p.lastScrollback, p.lastScrollTotal, sb, total)
			if first := sb - p.scrollOffset; evicted != 0 || first != p.lastFirstDoc {
				p.viewportDirty = true
			}
		}
		p.lastScrollback, p.lastScrollTotal = sb, total
		p.lastFirstDoc = sb - p.scrollOffset

		d := sc.TakeDamage()
		if p.viewportDirty {
			d.Full = true
			p.viewportDirty = false
		} else if p.scrollOffset > 0 {
			d.Rows = viewportDamageRows(d.Rows, p.scrollOffset)
		}
		damage = d
		if t := sc.Title(); t != "" {
			p.title = t
		}
		events = sc.DrainEvents()

		if alt := sc.Modes().AlternateScreen; alt != p.lastAlt {
			p.lastAlt = alt
			p.sel.Clear()
			a.clearSearch()
			p.clearImages()
		}
		a.syncSelection(sc)
		var selPtr *selection.Range
		if !p.sel.Empty() {
			r := p.sel.Range
			selPtr = &r
		}
		// Search ranges are absolute; new scrollback, eviction or an ED 3
		// scrollback clear can shift or invalidate them, so drop the highlight
		// when the document moved.
		if len(p.searchMatches) > 0 && (sc.ScrollbackTotal() != p.searchTotal || sb != p.searchSB) {
			p.searchMatches = nil
			p.searchIndex = 0
		}
		var searchCurrent *selection.Range
		if len(p.searchMatches) > 0 {
			p.searchIndex = min(max(p.searchIndex, 0), len(p.searchMatches)-1)
			searchCurrent = &p.searchMatches[p.searchIndex]
		}

		cur := sc.Cursor()
		focusedCursor := active && a.focused
		if focusedCursor && cur.Blink && cur.Visible && p.scrollOffset == 0 && !sc.Modes().SynchronizedOutput {
			blinkOn = blinkPhase(gtx.Now)
			gtx.Execute(op.InvalidateCmd{At: nextBlink(gtx.Now)})
		}
		images := p.renderImages(sc, sb)
		virtual := p.renderVirtualImages()
		// Copy the visible window under the lock, then draw outside it.
		snap = sc.FillRenderSnapshot(&p.snap, p.scrollOffset, viewRows)
		drawView = render.View{
			ScrollOffset:          p.scrollOffset,
			CursorOn:              blinkOn,
			CursorHollow:          !focusedCursor,
			Selection:             selPtr,
			SelectionColor:        selectionNRGBA(a.opts.SelectionColor),
			Search:                p.searchMatches,
			SearchCurrent:         searchCurrent,
			Images:                images,
			VirtualImages:         virtual,
			TransparentBackground: a.opts.Background != nil,
		}
	})
	if snap != nil {
		p.rnd.Draw(snap, damage, drawView)
	}
	return events
}

// tickAnimations advances terminal-driven kitty animations for a visible pane
// and schedules the next repaint. Hidden tabs are not ticked; when they become
// visible the loop catches up (bounded to avoid a long stall after a pause).
func (p *paneState) tickAnimations(gtx layout.Context) {
	now := gtx.Now
	for id, anim := range p.animations {
		if anim.play != 2 && anim.play != 3 || len(anim.frames) < 2 {
			continue
		}
		if !p.hasPlacementFor(id) {
			continue
		}
		if anim.next.IsZero() {
			anim.next = now.Add(anim.delay())
		}
		changed := false
		for steps := 0; steps < 64 && !anim.next.IsZero() && !now.Before(anim.next); steps++ {
			switch {
			case anim.current+1 < len(anim.frames):
				anim.current++
			case anim.play == 2:
				// Loading mode: wait at the last frame for more data.
				anim.next = time.Time{}
			default:
				if anim.loop > 1 {
					anim.loopsDone++
					if anim.loopsDone >= anim.loop-1 {
						anim.play = 1
						anim.next = time.Time{}
						break
					}
				}
				anim.current = 0
			}
			if anim.next.IsZero() {
				break
			}
			changed = true
			delay := anim.delay()
			if delay <= 0 {
				anim.next = now
			} else {
				anim.next = now.Add(delay)
			}
		}
		if changed {
			p.refreshAnimation(id)
		}
		if !anim.next.IsZero() {
			gtx.Execute(op.InvalidateCmd{At: anim.next})
		}
	}
}
