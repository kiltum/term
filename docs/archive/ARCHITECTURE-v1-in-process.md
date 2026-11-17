# Architecture — v1 in-process implementation

> **Archived reference (2026-11-17).** This describes the v1 implementation
> still present in the tree while M6 is in design. It is kept because parser,
> renderer, snapshot, image and config details remain useful during the
> transition. The target architecture is [ARCHITECTURE.md](../ARCHITECTURE.md).
> Do not update this file to match new code; add a new design document instead.

## Principles

1. **Pure core, effectful shell.** `vt` parses bytes and mutates a screen model;
   it never touches the OS. Everything with side effects lives above it.
2. **One parser goroutine.** Bytes reach the screen from exactly one goroutine.
   The UI observes snapshots; it never mutates the screen.
3. **Reversible choices.** Renderer, config format and platform glue sit behind
   interfaces so they can be replaced without touching the core.
4. **Protocol is the product.** The sequence matrix in `docs/PROTOCOL.md` is the
   contract. `TestProtocolCoverage` parses it and requires every v1 ID to be
   registered against an existing test, so the matrix and the test suite cannot
   drift apart.

## Layers

```
┌───────────────────────────── cmd/term ─────────────────────────────┐
│ flags → config load → app bootstrap → ui.Run                       │
└───────────────┬────────────────────────────────────────────────────┘
                │
      ┌─────────▼─────────┐        ┌────────────────────────┐
      │    internal/ui    │◄──────►│ internal/input         │
      │ windows, keymap   │        │ key/mouse encoding     │
      └─────────┬─────────┘        └────────────────────────┘
                │
      ┌─────────▼─────────┐        ┌────────────────────────┐
      │ internal/session  │───────►│ internal/pty           │
      │ PTY + vt.Screen   │        │ spawn, resize, signals │
      └─────────┬─────────┘        └────────────────────────┘
                │
      ┌─────────▼─────────┐
      │        vt         │  pure parser + screen model
      └─────────┬─────────┘
                │ damage + row snapshots
      ┌─────────▼─────────┐
      │ internal/render   │──► image.RGBA ──► internal/ui (Gio) ──► Metal
      └───────────────────┘
```

Data flow:

- **Output:** PTY → `session` reader → `vt.Screen.Write` → (a) updated grid and
  damage, (b) response bytes → PTY.
- **Input:** window event → `internal/input` (mode-aware encoding) → PTY.
- **Frames:** UI tick → for each visible pane, damage/rows copied into that
  pane's `vt.RenderSnapshot` under its session lock → shaping and draw outside
  the lock. The renderer consumes the snapshot (or a live screen in tests), so
  image scaling and glyph rasterisation cannot stall the parser or any child
  process. Hidden tabs are sized and drained but not drawn.

## Package responsibilities

| Package | Owns | Must not import |
|---|---|---|
| `vt` | parser, screen, modes, scrollback, OSC/DCS dispatch, responses | UI, `os`, `time`, `net`, cgo |
| `internal/pty` | child process, PTY master, window size, SIGWINCH | `vt`, UI |
| `internal/session` | reader loop, write-back, resize orchestration, damage wakeups | renderer, UI |
| `internal/render` | software frame rendering, glyph mask cache, damage repaint | PTY, Gio, config |
| `internal/input` | keyboard/mouse encoding and keymaps | PTY, renderer |
| `internal/keybind` | key-spec parsing, action vocabulary, defaults, lookup | vt, UI, Gio |
| `internal/ui` | Gio window, event loop, key mapping, tabs/splits, image presentation, IME commit | `vt` internals |
| `internal/config` | TOML schema, defaults, validation, themes | UI |
| `internal/state` | persisted last working directory | UI, `vt` |
| `internal/version` | linker-stamped release, commit and build date | UI, `vt` |
| `internal/platform` | cgo, macOS APIs, clipboard, notifications, process cwd | `vt` |

`internal/*` may import `vt`; `vt` never imports `internal/*`.
`internal/config` is one such importer, using `vt.ParseColor` and
`vt.DefaultScrollback`; that coupling is recorded again in the Config section.

## The `vt` core

### Parser

A two-stage design:

1. **Tokenizer** — the DEC ANSI state machine (`ground`, `escape`, `escape_*`,
   `csi_*`, `osc`, `dcs_*`, `apc`). It recognizes C0 controls, ESC, CSI, OSC,
   DCS and APC, collects parameters, and enforces string-length caps.
2. **Executor** — interprets each token against the screen and returns any
   response bytes.

Rules:

- The parser is incremental: arbitrary chunk boundaries must not affect the
  result. This is a fuzz invariant.
- Parameters default correctly (`CSI` with no parameter is `0` or `1` depending
  on the command, per xterm).
- Unknown sequences are consumed and discarded. They are never echoed.
- 8-bit C1 controls are not interpreted in UTF-8 mode; they are invalid and
  ignored (prevents C1 smuggling).
- No allocation per byte. String payloads reuse a bounded buffer.

### Screen model

- Cell: rune or grapheme-cluster reference, foreground/background/underline
  colors, an attribute bitset, and a width marker (`1`, `2`, or wide
  continuation).
- Grapheme clustering is mode 2027 and is **on by default**: flag/ZWJ sequences
  and combining marks are stored as one width-two cluster. An application can
  reset it for xterm-style wcwidth behavior; regional indicators then become
  one column each, zero-width marks do not consume a cell, and flag/ZWJ
  sequences remain separate cells, keeping line editors (fish, readline)
  aligned with the grid.
- The renderer draws a wide cell's cursor across both columns instead of using
  a single-cell cursor.
- Colors are a tagged union: default, palette index (0–255), or RGB. The 16
  base palette entries are theme-provided.
- Lines carry flags (wrapped, prompt marker) needed for reflow and OSC 133.
- Scrollback is a ring buffer of lines; the primary screen can scroll into it,
  the alternate screen cannot.
- Hot behavioral modes live in the typed `Modes` struct, so the parser, input
  and renderer read fields rather than map lookups. All mode metadata — set
  side effects, DECRQM state, XTSAVE support and reset behavior — lives in one
  `modeTable` in `vt/csi_modes.go`; report-only modes share one store. Adding a
  mode is one table row, and `TestModeTableCoversProtocolDoc` keeps the table
  aligned with `docs/PROTOCOL.md`.
- Damage is per-line dirty bits plus a cursor-dirty flag. Range-level damage
  rectangles can be added later without changing the interface.

### Resize and reflow

`Screen.Resize` rewraps the primary screen and its scrollback when the width
changes:

- A logical line is a run of consecutive `Line`s joined by `Line.Wrapped`. Only
  those runs are joined and rewrapped; an unwrapped line is truncated or padded
  in place, so hard line breaks and their content never move.
- Rewrapping preserves each `Cell` exactly (attributes, colors, underline color,
  cluster reference, hyperlink reference), and a wide cell and its continuation
  always land in the same row. When a wide cell no longer fits at the right
  edge it moves to the next row and the short row is padded.
- Padding blanks (unstyled, unlinked) at the end of a logical line are dropped
  before rewrapping, so narrowing does not manufacture blank rows. Colored or
  linked blanks are content and stay.
- `Prompt` and `ExitCode` stay on the first segment of a logical line.
- The reflowed stream is split between scrollback and the visible grid by
  anchoring at the newest lines and then moving the split so the cursor stays
  visible. The cursor is mapped through its logical offset within the run, not
  its old screen row, and is then clamped to the new bounds. Width changes can
  therefore move lines in and out of the scrollback, which still respects its
  configured cap.
- A height-only resize keeps the old truncate/pad behavior because no wrap can
  change.
- The alternate screen is never reflowed: it has no scrollback and applications
  repaint it after `SIGWINCH`. It keeps the truncate/pad path. The hidden
  primary screen is still reflowed so leaving the alternate screen shows
  correctly wrapped content.

The UI integrates selection in `internal/ui`: a primary press selects when the
application is not using the mouse, and Shift+drag selects while mouse reporting
is active (the xterm convention for taking the mouse back). A drag is
cell-granular; a second click selects a word and a third a line. `Cmd+C` copies
the range through the Gio clipboard, joining soft-wrapped rows and trimming
trailing blanks. Typing, resizing, an alternate-screen switch or a full reset
clears the selection.

Document rows are absolute (row 0 is the oldest retained scrollback line).
Normal scrolling keeps a row on the same text because the scrollback grows and
the visible row shrinks by the same amount, so the selection needs no shift.
When the scrollback is full each new line evicts the oldest and every retained
row moves down by one; `Screen.ScrollbackTotal` (a cumulative push counter)
lets the UI distinguish that case and shift the selection accordingly.
`Screen.ScrollbackWrapped` supplies the wrap flag for scrollback rows so copy
does not insert newlines inside a logical line that has scrolled away.

### Tabs, splits and pane state

A window owns a list of tabs; each tab is a binary split tree whose leaves are
panes. A pane is a session, its renderer, its snapshot, scroll state, selection,
search results and inline images. `internal/ui` keeps the focused pane embedded
in the window state so key, pointer, search and menu paths read and mutate the
active pane directly; switching a tab or focus assigns a different pane and
nothing else has to be rewired. `Options.NewSession` is the factory the UI calls
for a new tab or split, so the shell, environment, theme and scrollback setup
live in `cmd/term`, not in the UI.

Each frame lays out every tab into the window's content rectangle (below the tab
bar, which appears only with more than one tab) with a one-device-pixel gap
between siblings. All panes are sized and resized, including hidden tabs, so a
background shell keeps the terminal's current width; only the active tab is
drawn. Hidden panes still consume damage and drain events under their session
lock, and their renderer is marked for a full repaint before they are shown, so
output, notifications, titles and images do not queue up behind a hidden tab.

Pointer events are hit-tested against the tab bar and the active tab's pane
rectangles, then translated into pane-local coordinates before the existing
selection, link and mouse-reporting code sees them. A press in another pane
focuses it and sends focus-out/focus-in to children that enabled DECSET 1004;
a selection drag may cross a divider and stays anchored to the pane it started
in. Closing a pane promotes its sibling, closing the last pane closes its tab,
and closing the last tab closes the window. `-e` sets `ExitOnSessionEnd` so its
run-to-completion command closes the whole window even if other tabs exist.

Split ratios are draggable: each internal node records its pixel bounds and gap
during layout, pointer presses hit-test the divider before panes, and a drag
clamps both sides to a minimum size. A pointer press on a divider is consumed,
so it cannot start a selection or reach mouse reporting. Directional focus
(`cmd+alt+arrows`) picks the nearest pane wholly in that direction, preferring
orthogonal overlap, and falls back to the nearest centre. The tab strip scrolls
horizontally when tabs exceed the window: wheel deltas move it, clicks account
for the offset, and the active tab is revealed after creation, switching or a
resize without undoing a deliberate manual scroll.

Font zoom is per pane: the configured `font-size` is the shared base and each
pane records a device-pixel delta that the zoom actions change only for the
focused pane. A new tab or split inherits the focused pane's delta. The pane's
renderer is rebuilt with the new metrics, its grid is recomputed, and the PTY
window size follows, so a zoomed split and its neighbour keep independent
fonts. A config reload changes the shared base and preserves each pane's delta.

With one tab and one pane the grid follows the window, and a core-initiated
window operation (DECCOLM, `CSI 8/4 t`, maximize) resizes the window as before.
With splits, the split geometry owns the grid: a core resize applies to its pane
and the next frame restores the pane's laid-out size. Named layout profiles
remain future work; per-pane font sizes are part of the macOS polish milestone
(M5).

### Responses

Some sequences ask the terminal questions. `Write` returns those reply bytes to
the session, which forwards them to the PTY. Responses must be:

- ordered with respect to input processing,
- bounded in size,
- never derived from clipboard or config secrets.

### Window operations and the virtual window

The core has no window, but applications still send XTWINOPS. `vt` therefore
models a small virtual window: a display size (1920x1080 device pixels), cell
metrics from `SetCellSize`, a window position, an iconified flag, maximize and
fullscreen save slots, and title stacks. Resize operations (`CSI 8/4 t`,
DECSLPP, maximize, fullscreen) resize the grid through the normal `Resize`
path; the UI observes the new dimensions and may apply them to the real window.
Reports (`CSI 11/13/14/15/16/18/19 t`, push/pop title) answer from this model.
This keeps window control testable headlessly and out of `vt`'s purity budget.

### Color parsing

`ParseColor` accepts `#RGB...`, `rgb:`, `rgbi:` and the Xcms color spaces
(CIEXYZ, CIEuvY, CIExyY, CIELab, CIELuv, TekHVC). The conversion ports Xlib's
default linear-RGB characterization, including its D65-like white point,
intensity tables and TekHVC gamut compression, because applications round-trip
and compare these values against xterm.

### Determinism

No clocks, randomness, goroutines or global mutable state. Blink phases and
cursor animation are renderer concerns, not core state.

## Session and threading

```go
func (s *Session) readLoop() {
	buf := make([]byte, 32<<10)
	for {
		n, err := s.pty.Read(buf)
		if n > 0 {
			s.mu.Lock()
			reply := s.screen.Write(buf[:n])
			s.mu.Unlock()

			if len(reply) > 0 {
				s.writePTY(reply) // serialized with user input
			}
			s.markDirty()
		}
		if err != nil {
			s.signalExit(err)
			return
		}
	}
}
```

- Exactly one goroutine calls `screen.Write`.
- The UI copies each visible pane's window into that pane's
  `vt.RenderSnapshot` under its session lock, then releases the lock and
  draws. The copy is the only screen work that holds a lock; scaling images,
  rasterising glyphs, rebuilding search buckets and compositing happen outside
  it. Hidden tabs take damage and drain events under a short lock but are not
  drawn.
- PTY writes (input and replies) are serialized by one writer mutex so escape
  responses cannot interleave with keystrokes.
- Resize is ordered: update `vt` dimensions, then the PTY window size (which
  raises `SIGWINCH` in the child), then invalidate renderer metrics. The PTY
  winsize includes the pixel dimensions from the current cell metrics, so
  graphics-aware programs can size images without a query round trip.

## Rendering

Pipeline per frame:

1. **Copy the frame.** Under the session lock, take damage and copy the visible
   window into a `vt.RenderSnapshot`; draw outside the lock. (M2 rendered
   under the lock; the snapshot is the tabs/splits foundation.)
2. **Draw backgrounds** for the row, resolving default, palette and RGB colors.
3. **Draw glyphs** from a bounded LRU per-glyph mask cache, applying attributes
   and decorations.
4. **Draw the cursor** using the DECSCUSR style. A pane that does not have
   keyboard focus — an inactive split, or any pane of an unfocused window —
   draws a hollow outline around the whole cell instead, so focus is visible
   even when cursor blinking is off. The configured block/bar/underline style
   belongs to the focused pane of the focused window.
5. **Present** the resulting `image.RGBA` through Gio as one texture.

Synchronized output (DECSET 2026) is enforced by the UI damage watcher: frames
are coalesced while the mode is set, with a one-second safety timeout, and a
normal frame is scheduled as soon as the application resets it.

Reverse video (DECSCNM, mode 5) is a presentation state: the renderer swaps
each cell's resolved foreground and background, XORed with the cell's SGR 7
attribute (so a reversed cell in reverse-video mode looks normal), and uses the
default foreground as the row background. Changing the mode marks the screen
fully damaged.

Window padding is a layout inset: the tab bar and background image keep the
full width while the split tree is laid out inside the padded content. The
optional background image is scaled to the content rectangle with `cover`,
`contain`, `stretch` or `tile`, premultiplied by its opacity and cached by
image identity and size. When it is active the UI sets
`View.TransparentBackground`; the renderer clears default-background cells to
transparent so the image shows through, while explicit cell backgrounds,
selection/search tints, inline images, glyphs and the cursor are drawn
normally. The pane images therefore composite over one shared window image,
including across splits and under the padding. Window opacity is applied
through the platform layer on the first frame and after a reload, because it is
an AppKit window property.

The renderer is a concrete software renderer, not a backend interface:

```go
r, _ := render.New(fontPx) // device pixels
r.Resize(pixelWidth, pixelHeight)
r.Draw(screen, screen.TakeDamage())
paint.NewImageOp(r.Image()).Add(gtx.Ops)
```

`internal/ui` owns the Gio window, event loop and presentation; `vt` and
`internal/session` do not depend on Gio. See ADR 0002 and ADR 0005.

### Text and fonts

- The default face is Go Mono (`x/image/font/gofont/gomono`) parsed with
  `x/image/font/opentype`; `font-family`/`font-file` replace it. Cell metrics
  come from the face; glyph masks are cached by `(text, cells)`.
- A missing primary glyph is resolved through the fallback chain, and emoji
  clusters can be rasterised by the platform. Non-ASCII text, grapheme
  clusters and emoji use the per-cell path.
- `font-ligatures = true` opts into shaping for printable ASCII, primary-font,
  style-uniform runs. `internal/render` shapes the run with
  `github.com/go-text/typesetting`, rasterises the resulting glyph IDs through
  `x/image/font/sfnt` and `x/image/vector`, and composites one mask over the
  run's backgrounds. Only runs whose glyph IDs actually changed replace the
  per-cell path; the run mask widens when shaped advances put the final glyph's
  ink past the run's cell span, so the last character is not clipped. See ADR
  0010.
- OSC 22 pointer shapes are mapped through a fixed allowlist to platform
  cursors and clipped to the reporting pane, so split panes can differ. OSC 50
  is reported by the core and applied per pane only when
  `font-osc50 = true`; the family is resolved as an installed font and the
  change is rate-limited, since terminal output is untrusted. The option is on
  by default and can be disabled with `font-osc50 = false`.
- Attribute effects: bold brightens indexed colors and offsets a second glyph
  pass; reverse, conceal, faint, underline (single, double, curly, dotted and
  dashed), strike and overline are applied.

### Selection

`internal/selection` is the pure selection model between `vt` and the UI. It
uses absolute document coordinates: row 0 is the oldest retained scrollback
line, rows increase through the live screen, and columns are 0-based cells. The
UI maps a pointer row by adding `ScrollbackLen()` and maps a document row back
to a viewport row with the current scroll offset, so a selection survives
scrolling without being rewritten.

`Range{Anchor,Focus}` stores two inclusive endpoints; `Normalize` orders them
and `Contains` answers cell membership. `Selection.Start`, `Extend` and `Clear`
own the active state and expand the range for the mode. Character mode keeps
the two cells, word mode expands each endpoint to a run of letters, digits,
underscores and non-space non-punctuation non-ASCII cells (CJK and emoji
therefore form words), plus any runes in `Source.WordChars`
(`[selection] word-chars`), and line mode expands each endpoint to its whole
row. Whitespace always terminates a word.

`Text` extracts clipboard text through caller-supplied row and wrapped-row
accessors. Soft-wrapped rows are joined without a newline, hard rows are
separated by `\n`, each row's trailing spaces are trimmed while interior spaces
are preserved (xterm copies the trailing padding too; trimming is a deliberate
choice), and wide continuation cells are skipped so a glyph is never
duplicated. Nil and out-of-range rows read as blank, so a stale range cannot
panic the UI.

The renderer's `View.Selection` is an optional `*selection.Range` in those same
document coordinates. Selected cells get a fixed translucent blue blended into
their resolved background before the glyph is drawn; the accent stays readable
on light and dark themes. A selection change invalidates the visible rows it
left and entered, so a drag repaints without a full frame. `View.SelectionColor`
lets the UI theme the accent: a zero alpha keeps the built-in blue, and a
non-zero alpha selects the color while keeping the fixed translucent blend.

### Search

`internal/search` is the pure scrollback search model. Its `Source` mirrors the
selection accessors and adds `Wrapped`: `Line(absRow)` returns a document row's
cells or nil out of range, `CellText` resolves grapheme clusters and `Wrapped`
reports a soft wrap into the next row. Rows use the same absolute document
coordinates as selection, so a match found in scrollback survives scrolling and
maps to the viewport through the current offset.

`Find(src, query, Options{Case, MaxMatches, MaxRows})` returns
`[]selection.Range` for every non-overlapping match. Soft-wrapped rows are
joined into one logical line so a query can span the wrap boundary; an
unwrapped row ends the line and is a hard boundary. Matching is smart-case by
default: case-insensitive unless the query contains an uppercase letter;
`CaseSensitive` and `CaseInsensitive` force a mode. Results are capped at
`DefaultMaxMatches` (10,000), rows are bounded by `MaxRows`, and the scan stops
when the `Line` accessor reports the end with nil. Continuation cells are
skipped when mapping matched text back to columns, so a wide glyph is reported
at its lead cell, and all runes of a grapheme cluster share one cell reference,
so a range highlights and copies whole cells.

`View.Search` carries all matches and `View.SearchCurrent` the focused one, in
document coordinates. Ordinary matches get a fixed translucent amber highlight;
the current match is a stronger orange, is drawn after the selection blend and
wins when a cell belongs to both. A wide cell highlights when either of its
columns is covered. The renderer remembers the visible rows of the previous
search state and viewport window and adds the rows left and entered to the
damage list, so scrolling or moving the highlight repaints with empty terminal
damage. Search colors are fixed for now; the selection accent is themeable with
`theme.selection`.

The UI opens a query prompt when the `search` action fires (Cmd+F by
default). It calls `platform.PromptText` off the event loop (the dialog
blocks), then, on a background goroutine, copies the newest 20,000 retained
rows into a `vt.RenderSnapshot` under a short lock and runs `Find` over that
copy, shifting match rows back to absolute document coordinates. The cap keeps
a very large configured scrollback from allocating gigabytes in one user
action. The frame loop applies the result through a channel and discards a scan
whose query is already stale, so a large scrollback cannot stall a frame or
hold the session lock. It stores the matches, focuses one, and scrolls the viewport so
it starts at the top of the view. Cmd+G and Shift+Cmd+G move to the
next/previous match; Escape clears the highlight instead of being sent to the
application, and the results are dropped when a resize, an alternate-screen
switch, an ED 3 scrollback clear or new scrollback changes the document. These
keys are defaults in `[keybindings]` and can be rebound.

### Inline images

Three protocols share one pipeline:

- **iTerm2 OSC 1337** `File=` and `MultipartFile=`: base64 image data with
  width/height in cells, pixels or percent, auto format detection, and aspect
  preservation.
- **kitty APC `G`**: direct-stream PNG, RGB or RGBA data, zlib compression,
  chunking, transmit-only and stored `a=p` placements, queries and deletion.
  Images may be named by id (`i`) or by client image number (`I`), where a
  number resolves to the newest image created with it; a number creation reply
  carries both the assigned id and the original number.
  File, temporary-file and shared-memory transfers are refused: output never
  causes the terminal to read a local path. Full-canvas animation frames
  (`a=f`) and playback control (`a=a`) are supported; partial-frame composition
  (`a=c`) is rejected and `e=c` is not advertised. Successful animation-control
  and delete commands are silent, as in kitty, so a client that does not read
  replies cannot leave `OK` text in the shell. `U=1` virtual placements
  plus U+10EEEE placeholder cells (row/column/high-byte diacritics) are stored
  on `Cell` and rendered as image slices, so they follow text, scrollback and
  reflow.
- **Sixel DCS** `Ps;Ps;Ps;q`: a sixel stream is decoded in the core into raw
  RGBA and emitted with format `rgba`. The decoder handles the 256 color
  registers (`#Pc` and `#Pc;Pu;Px;Py;Pz` with HLS or RGB percentages, VT340
  defaults, persistent until RIS/DECSTR), raster attributes, `!Pn` repeats,
  `$` and `-`, and both opaque and transparent (P2=1) backgrounds. It reuses
  the same placement helper as the other protocols, so the cursor advances by
  the cell span and `DocumentRow` is computed identically. The Pan:Pad aspect
  ratio is ignored (square pixels).

The `vt` core validates the sequence, decodes only the image header for
dimensions (or, for sixel, the pixel buffer), enforces the byte/pixel caps,
computes the display cell span and advances the cursor past the placement. It
emits one `EventImage` carrying the
data, source/display dimensions, cell span, offsets, z-index and a monotonic
`DocumentRow` (cumulative scrollback pushes plus the cursor row). `vt` never
keeps decoded pixels; a query response is the only side effect sent back to the
PTY.

`cmd/term` provides `term icat`, a built-in viewer that sends kitty direct
placements, full-frame GIF animations and optional `--unicode-placeholder`
cells. `internal/ui` decodes PNG/JPEG/GIF or raw RGB/RGBA once and keeps
placements in monotonic document coordinates. The declared pixel size is checked and room is
made in the budget before decoding, so a rejected image cannot spike memory.
Each frame converts them to retained document rows by subtracting the current
eviction count, so images scroll with their text. `internal/render` scales
placements through a bounded cache and composites them over the cell
backgrounds and glyphs, below the cursor. Width reflow maps
each placement anchor through the same logical-line rewrap as the cursor and
emits an image-move event, so the image stays with its line instead of covering
text. A resize keeps placements; a terminal reset or alternate-screen switch
clears them, and a kitty delete event removes matching ids. The UI and the core
each keep at most 32 placements.

Caps live in `vt`: 32 MiB per image, 64 MiB of stored kitty images, 16 Mi pixels
and 16384 pixels per side, clamped to 1000 columns by 500 rows for cursor
movement. Because sixel emits RGBA at four bytes per pixel, its 32 MiB byte cap
is the binding limit at 8 Mi pixels; the decoder also bounds the columns one
sequence may process so repeated runs cannot amplify a small payload into
unbounded work. Decoding errors and unsupported formats are discarded without
affecting surrounding text.

The image budget is enforced in units, not just bytes. The kitty store charges
each stored image its payload plus fixed per-image and per-frame overhead and
caps the store at 64 images and 1024 frames per image, so a flood of tiny frames
cannot hide behind the byte cap. The UI keeps at most 32 decoded placements and
a 64 Mi-pixel decoded budget; an animation keeps at most 512 frames and 64 MiB
of compressed frame data per image. A `U=1` virtual placement clamps its display
cell span to the same per-side and area pixel caps before the core emits the
event. The renderer bounds its scaled-image cache (64 entries and 64 MiB) and
prunes entries whose placement left the view. A normal virtual canvas is cached
like any other placement; one larger than 4 Mi pixels is instead drawn one cell
at a time from its source sub-rectangle through a reusable cell-sized scratch
buffer, so a hostile span cannot force a giant allocation. Animation roots are
pruned when no placement references the image id, and frames for an unplaced
image are neither decoded nor ticked. Images composite only onto rows repainted
in the current frame, so a translucent placement cannot accumulate alpha across
partial frames.

## Input

- `internal/platform` owns the small macOS shims that Gio does not expose: an
  `NSWindow` no-op `-doCommandBySelector:` so AppKit's text-editing selectors
  (Ctrl+O/I/D and similar) do not play the system alert next to the byte the
  terminal sends, an `applicationShouldHandleReopen:` hook that opens a window
  when the app is running with none visible, `setApplicationIconImage:` so the
  running binary shows the embedded icon without an app bundle, and
  `proc_pidinfo` for a child shell's working directory. All are cgo glue
  confined to `internal/platform`; the terminal's own bell remains an
  `osascript` child. The icon package at the repository root embeds
  `icon/png/terminal-512.png` on the macOS icon grid (824×824 artwork centered
  on a 1024×1024 canvas); packaged builds use the prepared `.icns`, `.ico` and
  hicolor assets under `icon/platform/`.

- macOS Control+printable and Command+Option printable chords: AppKit names
  keys by the active layout, and for Command+Option it calls neither
  `insertText:` nor `doCommandBySelector:`, so Gio either reports Ctrl+D as the
  layout character (`в`) or drops the chord. `internal/platform` installs a
  local `NSEvent` monitor scoped to Gio views; it maps the physical key code to
  a US base key and forwards the chord through the normal key path. Ctrl+D (and
  other Control chords) therefore work on any input source, and `cmd+alt+r`,
  `cmd+alt+w` and similar bindings reach `[keybindings]`. Command chords are
  claimed only when a binding owns them; an unbound Command chord is returned
  to AppKit so Hide, Minimize, Spotlight and similar menu shortcuts keep
  working. Arrow/function-key chords keep the normal Gio path.
- Encoding follows legacy xterm and honors application cursor keys. Modified
  keys use xterm modifier parameters; `modifyOtherKeys` levels 1/2 and the
  kitty keyboard protocol flags 1/2/4/8/16 are encoded in `internal/input`.
  Plain and Option-composed text still arrives through Gio's `key.EditEvent`
  and is written as text, except under kitty flag 8 where the key is reported
  once as CSI u.
- Mouse reporting supports X10, VT200, button-event and any-event modes with
  SGR (1006), UTF-8, urxvt and legacy encodings. Coordinates are cell-based;
  wheel and drag are reported. With mouse reporting off, the wheel scrolls the
  scrollback viewport; Shift+drag selects instead of reporting while it is on,
  and Shift+wheel always scrolls the viewport.
- OSC 8 links are scheme-allowlisted and sanitized in the core, underlined by
  the renderer, and opened only after a Command/Ctrl-click confirmation that
  shows the full URI; the macOS backend re-checks the scheme before calling
  `/usr/bin/open`. The child environment advertises
  `TERM=xterm-256color`, `COLORTERM=truecolor`, `TERM_PROGRAM=term`,
  `TERM_PROGRAM_VERSION` from the build identity, and `FORCE_HYPERLINK=1`.
  The last is the community convention (supports-hyperlinks and tools such as
  Claude Code) for telling a program that OSC 8 links are welcome even when the
  terminal is not in its allowlist; links remain sanitized, underlined and
  confirmation-gated.
- Focus events (DECSET 1004) are sent on key focus changes.
- Bracketed paste wraps clipboard data; Cmd+V reads the clipboard through Gio's
  asynchronous transfer API. A paste containing newlines or control characters
  is confirmed through `internal/platform` before it is sent (configurable with
  `[paste] warn`).
- Scrollback is navigated with the wheel, Shift+PageUp/PageDown and
  Shift+Home/End. Typing returns to the live screen.
- Text input arrives from Gio as `key.EditEvent` and is written to the PTY as
  committed text. A preedit overlay is not implemented yet.
- Keyboard events are routed to a focused tag. Each frame registers
  `event.Op` + `key.InputHintOp` + (when needed) `key.FocusCmd`, and drains
  events with `gtx.Event` using explicit filters for Tab/Return/arrows/function
  keys plus a catch-all for printable keys. Without the focus filter Gio drops
  `EditEvent` and the platform beeps on command keys.
- Window-local shortcuts are looked up in `[keybindings]` before key routing;
  Cmd+Q quits and Cmd+W closes the focused pane (and the window when it was
  the last pane) by default, and other Command shortcuts are not forwarded.

## Config

- TOML loaded from `$XDG_CONFIG_HOME/term/config.toml` (or
  `~/.config/term/config.toml`) or an explicit `-config` path, decoded over
  defaults with strict unknown-field checking and validated. The pre-XDG
  `Application Support/term/config.toml` is read only when the new default is
  missing.
- First launch with no command-line flags writes a commented default config to
  the XDG/`~/.config` path when neither that file nor a legacy
  Application Support config exists. The directory is created `0700`, the file
  is written atomically with mode `0600`, and the content is exactly
  `config.Dump(config.Default())`, so the first window runs with the same
  defaults and the user has a complete starting file to edit. A creation
  failure is logged and the built-in defaults still run. Explicit `-config`,
  `-e`, `-font-size` or informational flags do not create or change files.
- `term -dump-config` writes the effective configuration to stdout with a
  comment for every option. Values that still match their default are
  commented out and the active lines reproduce the current settings, so
  redirecting the dump produces a valid starting file and re-dumping a config
  shows the defaults it has not set.
  Relative theme and font paths are resolved against the config file's
  directory.
- Fonts: `font-family` names an installed family (searched in the system and
  user font directories), `font-file` points at a `.ttf`/`.otf`/`.ttc`/`.otc`
  and overrides it, `font-index` selects a face in a collection, `font-size` is
  in points, `line-height` multiplies the natural line height and
  `font-ligatures = true` shapes printable ASCII runs for programming
  ligatures and `font-osc50 = true` lets applications change a pane family
  with OSC 50 (on by default; set `false` to disable). Empty family/file keeps
  the embedded Go Mono. `font-family-bold`, `font-family-italic` and
  `font-family-bold-italic` select styled faces; empty values try the primary
  family's matching face and otherwise keep the primary face (bold is
  synthesized with a second pass and italic stays upright). A styled run uses
  its own face, so ligature shaping applies to regular-style ASCII text.
- Fallback: with `font-fallback = true` (the default) the renderer resolves a
  missing glyph against an ordered system chain (Menlo, STIX Two Math, Apple
  Symbols and Hiragino on macOS; DejaVu/Noto on Linux). `fallback-fonts` adds
  installed families tried first, and an unknown family is a startup error. The
  choice is cached per first rune; fallback glyphs use the primary cell width
  and baseline, so mixed text stays on the grid. Nerd Fonts add private-use
  icon glyphs and are useful in `fallback-fonts`.
- Color emoji: emoji-presentation clusters (Emoji_Presentation ranges or VS16)
  are rasterised by the platform through `Options.ColorGlyph`. On macOS a
  CoreText/CoreGraphics shim draws the shaped cluster into a cell-sized
  premultiplied RGBA image; `emoji-font` selects a family such as
  `"Noto Color Emoji"` and empty uses the system emoji font. Rasterisation runs
  on a worker goroutine (with the OS thread locked) and wakes the window when
  an image is ready, so a slow color font cannot stall the event loop. Results
  are cached and negative results are remembered. The system Apple emoji font
  is fast; Noto Color Emoji's first paint can take about a second on macOS,
  after which its glyphs are cached. VS15 and text-presentation symbols stay
  monochrome. Linux has no color rasterizer yet (the interface is in place).
- Tab bar: `[tabbar]` sets `font-family`, `font-file`, `font-index` and
  `font-size` for tab labels without touching the terminal font; an empty
  family/file inherits the terminal font and `font-size = 0` derives the size
  from the bar height. Relative `font-file` paths resolve against the config
  file's directory. `[tabbar.colors]` overrides `foreground`, `background`,
  `active-background` and `accent`; empty values follow the theme and
  selection accent. `term -dump-config` emits both sections.
- Window: `[window] title`, `width` and `height` (device-independent pixels).
  `padding` insets the terminal panes from the window edges while the tab bar
  and background image keep the full width; `opacity` sets the macOS window
  alpha from 0.1 to 1. `quit-on-last-close = true` exits the process when the
  last window closes; with `false` the app stays running, a Dock click reopens
  a window, and the quit action (Cmd+Q) still exits. `-e` always exits when its
  command ends so a run-to-completion invocation cannot hang.
- Background image: `[background] image` names a PNG, JPEG or GIF (the first
  frame; relative paths resolve against the config directory), `fit` is
  `cover` (default), `contain`, `stretch` or `tile`, and `opacity` blends it
  from 0 to 1. The UI
  paints the scaled image once per content size behind every pane, so splits
  share one image and padding shows it. When an image is active, pane renderers
  leave default-background cells transparent while explicit backgrounds,
  selections, search highlights and the cursor stay visible.
- Session state: `$XDG_STATE_HOME/term/state.json` (or
  `~/.local/state/term/state.json`) holds the last working directory. It is
  runtime state, not config: writes are atomic and private, malformed state is
  ignored, and the file is safe to delete. New tabs/splits inherit the focused
  pane's shell directory; the first window uses the saved directory unless
  `[shell] working-directory` is set. The platform layer reads the shell
  process cwd (macOS `proc_pidinfo`, Linux `/proc/<pid>/cwd`) with OSC 7 as a
  fallback. Window placement is left to the OS and the initial size comes from
  `[window]`, matching other terminal emulators; window geometry is not
  persisted.
- Shell: `[shell] program`, `args` and `working-directory`; an empty program
  uses `$SHELL`, then the account shell from the directory service (a Finder
  launch inherits no `SHELL`), and `-e` overrides the section. Arguments are
  only defaulted to `-l` for the login shell when none are configured. An
  empty working directory keeps the invoking shell's directory, or starts in
  the home directory for a bundle launch.
- Launch environment: a GUI launch gets a sparse launchd environment. Empty
  `LANG`/`LC_*` values are dropped before the session starts, and when no
  locale survives, `LANG` is derived from the macOS user locale. This prevents
  bash `setlocale` warnings from inherited empty category variables.
- Theme: `[theme] name` selects a theme from the embedded Ghostty catalogue
  (`default` and `apprentice` are hand-written; every file in `themes/` is
  compiled in and selected by its name, case-insensitively). `term
  -list-themes` prints the catalogue. A name is mutually exclusive with `file`,
  which reads a kitty `.conf`, Ghostty TOML, YAML, iTerm2 `.itermcolors` or
  Apple Terminal `.terminal` theme.
  Explicit color keys override the selected theme; `selection` is the
  selection/search-accent color and `palette` holds the 16 ANSI colors.
  `session.Config.Init` applies it to the screen before output is read.
- Cursor: `[cursor] style` (`block`, `bar`, `underline`) and `blink` set the
  initial DECSCUSR state; applications can override it.
- Scrolling: `scrollback` bounds retained lines; `scroll-multiplier` is the
  number of lines per wheel notch when the application is not using mouse
  reporting.
- Search: `[search] case` is `"smart"` (ignore case unless the query contains
  an uppercase letter), `"sensitive"` or `"insensitive"`.
- Keybindings: `[keybindings]` is action-first, so `paste = "cmd+v"` reads as
  "paste is bound to Cmd+V"; a value may be an array of key specs and `"none"`
  unbinds the action. An action replaces all its previous keys. The parser
  accepts specs such as `"ctrl+shift+left"` and `"f5"`, canonicalizes modifier
  aliases (`cmd`/`super`) and matches exact modifiers. The UI consults the
  resolved table before normal key routing and consumes the chord, so a bound
  modified key cannot also reach the application as text or an escape sequence.
  Defaults cover copy, paste, search/navigation, new/close/quit window, tabs
  (`cmd+t`, `cmd+shift+w`, `cmd+shift+left/right`), splits and pane focus
  (`cmd+d`, `cmd+shift+d`, `cmd+w`, `cmd+[`/`cmd+]`, `cmd+alt+arrows`,
  `cmd+alt+r`, `cmd+alt+w`),
  line/page/top/bottom scrolling and font zoom. Profiles are future work.
- Safety settings default to the cautious choice:
  - `[clipboard] osc52 = "ask" | "allow" | "deny"` (default `"ask"`). OSC 52
    reads are always denied by the core and have no configuration switch.
  - `[notifications] enabled = true` gates OSC 9/777 desktop notifications.
  - `[bell] sound = true` enables audible bell feedback.
  - `[paste] warn = true` warns before pastes containing newlines or control
    characters. `[paste] max-bytes` (default 1 MiB, up to 256 MiB) bounds one
    clipboard read; a larger paste is truncated only after confirmation. A
    large paste is streamed to the PTY in bounded chunks with backpressure, so
    the session write queue never silently drops it.
  - `[selection] copy-on-select = false`, `clear-on-copy = false`.
  The pure decisions live in `internal/policy` (clipboard policy, size cap,
  rate limiters, paste rule, sanitization); `internal/platform` performs the
  macOS effects (dialog, notification, beep).
- Config reload is live: `cmd+alt+r` or SIGHUP re-reads the file, validates and
  resolves everything first, then applies the theme/palette/scrollback/cursor
  to each screen under its lock and replaces window settings, keybindings,
  tab-bar style and renderer inputs. With `[reload] watch = true` (the default)
  a goroutine also polls the config path and requests the same reload after a
  settled file change; a missing, unreadable or invalid file leaves the old
  settings live and is not retried until the file changes again. Setting
  `watch = false` stops applying automatic changes without restarting. The
  command layer pre-validates the theme
  against a scratch `vt.Screen`; the returned `ApplyScreen` applies the fallible
  theme first, then the non-failing scrollback and cursor setters. A
  caller-supplied `ApplyScreen` failure returns before any window-level option
  is committed (earlier panes may have been mutated only in that
  impossible-after-prevalidation case). On success the window commits the new
  settings and marks every pane for renderer recreation; the next frame
  recomputes cell metrics, the PTY size and damage. A renderer rebuild failure
  keeps the previous renderer, logs a warning and remembers the attempted size
  instead of closing the window; startup still fails because there is no
  renderer to keep. `Cmd+Q` sets a process-wide closing flag in the window
  registry, and a window whose registration races the quit is refused and its
  session closed. A failed read/parse/resolve leaves the old settings
  untouched. Existing children are never restarted; shell/env changes affect
  only panes opened after the reload, while theme, scrollback, fonts, ligatures
  and UI settings apply live. Initial geometry, quit-on-last-close and the icon
  remain startup settings. Per-style font families, per-pane font zoom, padding,
  opacity and background images also apply live; keybinding profiles remain
  future work.
- `internal/config` uses `vt.ParseColor` and `vt.DefaultScrollback`, which the
  layering allows. The coupling means a `vt` color-parser API change is also a
  config change; record it in the ADR before stabilising `vt`.

## Error handling

- Library code returns errors wrapped with `%w`; no panics reachable from
  terminal input.
- Startup failures (config, fonts, PTY) are fatal with a clear message.
- Runtime failures (GPU device loss, child exit) are logged with `slog` and
  surfaced in the UI.
- Debug logging of escape sequences is opt-in and truncates payloads.

## Performance budgets

| Metric | Budget |
|---|---|
| Cold start to first frame | < 100 ms |
| Keypress to presented frame | < 10 ms p99 |
| Frame cadence | 120 Hz capable; no full redraw when idle |
| Parser throughput | ≥ 20 MB/s on arm64 |
| Memory, 10k-line scrollback | < 200 MB RSS |
| Resize with reflow | < 50 ms for a full screen |
| Full software repaint, 120×40 @ 28 px | < 15 ms (measured ~10 ms on M4) |
| Damaged-row repaint | < 3 ms (measured ~1.6 ms for 5 rows on M4) |

Recorded medians and the commands that produce them are in
`benchmarks/README.md` and `benchmarks/<goos>-<goarch>.txt`.

## Dependency policy

- `vt` stays dependency-light and pure Go. Permitted today: the standard
  library and `github.com/rivo/uniseg`. Adding a dependency there requires an
  ADR.
- App packages use `github.com/aymanbagabas/go-pty`, `gioui.org`,
  `golang.org/x/image` and `github.com/go-text/typesetting` (ligature shaping).
  cgo is confined as described in `CLAUDE.md`.
- Pin tool versions in `go.mod` once `go get -tool` is adopted (M0 follow-up).
