# 0009. Tabs and splits with per-pane terminal state

- Status: accepted
- Date: 2026-11-15

## Context

The v1 single-pane UI kept one session, one renderer, one snapshot and one set
of selection/search/image fields in `appState`. Tabs and splits need several
terminal panes in one window, each with an independent PTY and screen, while
keeping the existing input, selection, search and image paths unchanged.

Two constraints shape the design:

- every pane has its own session and therefore its own reader goroutine,
  damage watcher and PTY sizing;
- the UI must not block the event loop on session locks or on a hidden tab's
  output, and background tabs must still keep their grid in sync so a shell
  does not wrap at a stale width.

## Decision

- A window owns `tabs []*tabState`; each tab is a binary split tree
  (`paneNode`) with `splitSideBySide`/`splitStacked` axes and a 0.5 ratio. The
  active tab's tree is laid out into the content rectangle below a tab bar
  that appears only when there is more than one tab.
- Per-pane state lives in `paneState` (session, renderer, rect, snapshot,
  scroll, selection, search, images). `appState` embeds the focused
  `*paneState`, so existing methods keep operating on the active pane and a
  tab or focus switch is a pointer assignment.
- `Options.NewSession` is the session factory. `cmd/term` supplies the
  configured shell/env/theme/scrollback setup; the UI only asks for a new
  session when a tab or split is opened.
- Every frame lays out and sizes every tab, including hidden ones, so hidden
  shells see the current grid. Only the active tab is drawn. Hidden panes still
  drain damage and events under a short lock and mark the renderer for a full
  repaint before they become visible.
- Pointer events are hit-tested against the tab bar and the active tab's panes,
  then translated to pane-local coordinates. A press or wheel in another pane
  focuses it and reports focus-out/in to children that enabled DECSET 1004.
- Closing the last pane closes its tab; closing the last tab closes the
  window. `-e` sets `ExitOnSessionEnd` so a run-to-completion command closes the
  window even when other tabs exist.
- With one tab and one pane the previous window-derived/core-initiated resize
  logic is preserved. With splits, the split geometry owns the grid; a core
  window operation resizes its pane and the next frame restores the laid-out
  size.

## Consequences

- Tabs, splits and hidden output are testable as pure layout/state transitions;
  the renderer and session stay unaware of tabs.
- Each pane has a renderer image and a snapshot, so memory grows with visible
  and hidden panes. The caps already bound images per pane; the number of panes
  is user-controlled and a future layout limit can cap it.
- The tab bar is drawn as a small RGBA strip with a configurable face (Go Mono
  by default, or the terminal font when inherited), keeping the UI independent
  of Gio's text API and testable with pixel assertions. `[tabbar]` and
  `[tabbar.colors]` own its font and colors so they never intersect the
  terminal's font keys.
- Split ratios are draggable; the tree already stored ratios, so the model did
  not change. Layout profiles and per-pane font sizes remain future work.
- The tab strip scrolls horizontally when tabs exceed the window, and
  directional focus keys choose the nearest pane in that direction.

## Alternatives considered

- **One session multiplexing several screens:** would need a new PTY protocol
  and would give every child the same process; independent shells are the
  expected terminal behavior.
- **Draw only the active tab:** simplest, but hidden tabs would scroll back at
  the wrong width and accumulate unbounded event queues; the light hidden-pane
  drain avoids both.
- **Keep all pane fields in `appState` with a map:** more invasive to every
  existing method; embedding the active pane keeps the single-pane paths and
  tests intact.
