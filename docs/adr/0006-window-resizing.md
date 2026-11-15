# 0006. Applications may resize the text area

- Status: accepted
- Date: 2026-11-15

## Context

XTWINOPS (`CSI 8 t`, `CSI 4 t`), maximize/fullscreen, and DECCOLM after
Allow80To132 let an application change the terminal's text-area size. Earlier
matrix drafts marked this `out` so an application could not resize the user's
window. vttest and xterm-compatible programs rely on the behavior: vttest's
screen-features page switches to 132 columns, and terminal multiplexers and
full-screen programs resize themselves after opening.

`vt` models the text area and already resizes its grid for these sequences.
Leaving the OS window unchanged means the right or bottom of the grid is
clipped, and the PTY never receives `SIGWINCH`, so programs draw for a size they
do not have.

## Decision

The core remains the source of truth for the grid size. `internal/ui` adopts a
core-initiated size change: it resizes the PTY through `session.Resize`, then
asks the window manager to match the grid at the current cell size. Window-
initiated resizes still flow the other way, and the UI tracks the applied grid
size separately from the last window-derived size so the two directions do not
fight.

DECCOLM keeps xterm's safety default: it is ignored until the application
enables Allow80To132 (`CSI ? 40 h`). Requests are clamped by `vt` to 1000
columns and 500 rows. A window manager may decline the size; the terminal then
shows the grid clipped rather than looping or forcing the window.

## Consequences

- vttest's 132-column pages and multiplexers work as expected.
- An application can resize the window; the Allow80To132 gate and the clamps
  bound the effect. This is documented in `docs/SECURITY.md`.
- The PTY and grid stay consistent across both resize directions.
- The UI briefly draws at the old window size after asking for a resize; the
  next frame settles. Selection/search are cleared on a size change.
