# 0013. VT reset policy

- Status: accepted
- Date: 2026-11-16

## Context

RIS (`ESC c`) and DECSTR (`CSI ! p`) reset overlapping state. Independent
implementations drifted: a fresh screen, a full reset and a soft reset could
disagree about modes, rendition, margins, charsets, tab stops, saved cursors or
pending print state. One concrete symptom was NEL's reverse-wrap suppression
surviving a reset, so a backspace at the left margin failed to reverse-wrap
afterwards. DECSTR also has deliberate exceptions: it keeps the document and
does not disable mouse reporting.

## Decision

- `defaultModes` is the single literal that describes a fresh screen and the
  mode state both resets restore. RIS and DECSTR both start from it, so the two
  paths cannot drift apart.
- One `modeTable` in `vt/csi_modes.go` is the semantic source of truth for
  every mode: its set side effects, DECRQM state, XTSAVE support and reset
  handling. The hot `Modes` fields remain typed for the parser/input/renderer;
  report-only modes use one shared store instead of separate DEC/ANSI arrays.
  `TestModeTableCoversProtocolDoc` catches a documented mode with no row.
- `resetCommon` owns the transient state shared by both resets: rendition,
  margins, cursor style, pending wrap, pending print state, NEL's
  `suppressRevWrap`, placeholder/link state, charsets, tab stops, ANSI and extra
  modes, saved modes, saved cursors, the sixel palette, status-line state, the
  kitty flag stack and REP state.
- RIS resets the document as well: scrollback, the configured palette and
  default colors, titles and cwd, the alternate screen, images, both grids, the
  parser, the conformance level and the title stack. It returns a 132-column
  DECCOLM screen to 80 columns.
- DECSTR keeps the document, cursor position, scrollback, palette, images and
  title stack. It restores the default modes and `resetCommon`, then re-applies
  the mouse reporting mode and encoding it deliberately preserves, because
  xterm's soft reset does not disable mouse tracking.
- NEL sets `suppressRevWrap` so the backspace that follows it cannot
  reverse-wrap onto the previous line. Both reset paths clear the flag; a reset
  ends the logical line, so a later backspace at column 0 behaves normally.

## Consequences

- New shared reset state is added in one place, and tests compare a fresh
  screen, RIS and DECSTR against `defaultModes`.
- RIS is destructive by design; DECSTR is safe for applications that only need
  a rendition and mode reset. The split is explicit rather than accidental.
- The NEL case has a named regression: `TestResetClearsNELReverseWrapSuppression`
  in `vt/reflow_test.go`, alongside the reset-policy tests in
  `vt/reset_test.go`.

## Alternatives considered

- **Keep separate reset functions:** closer to how the sequences are described
  individually, but that is exactly where the drift and the NEL bug came from.
  Rejected.
- **Make DECSTR a full RIS:** simple, but it would destroy the screen contents
  and disable mouse reporting, both of which applications rely on.
- **Snapshot and restore the whole mode struct for DECSTR:** preserves mouse
  state but also preserves every other mode a soft reset must clear. Rejected;
  reset to `defaultModes` and restore only the documented exceptions.
