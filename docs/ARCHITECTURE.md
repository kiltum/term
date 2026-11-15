# Architecture

## Principles

1. **Pure core, effectful shell.** `vt` parses bytes and mutates a screen model;
   it never touches the OS. Everything with side effects lives above it.
2. **One parser goroutine.** Bytes reach the screen from exactly one goroutine.
   The UI observes snapshots; it never mutates the screen.
3. **Reversible choices.** Renderer, config format and platform glue sit behind
   interfaces so they can be replaced without touching the core.
4. **Protocol is the product.** The sequence matrix in `docs/PROTOCOL.md` is the
   contract; tests are named after its rows.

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
- **Frames:** UI tick → `Screen.SnapshotDamage` → row copy under lock →
  shaping + atlas + draw outside the lock.

## Package responsibilities

| Package | Owns | Must not import |
|---|---|---|
| `vt` | parser, screen, modes, scrollback, OSC/DCS dispatch, responses | UI, `os`, `time`, `net`, cgo |
| `internal/pty` | child process, PTY master, window size, SIGWINCH | `vt`, UI |
| `internal/session` | reader loop, write-back, resize orchestration, damage wakeups | renderer, UI |
| `internal/render` | software frame rendering, glyph mask cache, damage repaint | PTY, Gio, config |
| `internal/input` | keyboard/mouse encoding and keymaps | PTY, renderer |
| `internal/ui` | Gio window, event loop, key mapping, image presentation, IME commit | `vt` internals |
| `internal/config` | TOML schema, defaults, validation, themes | UI, `vt` |
| `internal/platform` | cgo, macOS APIs, clipboard, notifications (as needed) | `vt` |

`internal/*` may import `vt`; `vt` never imports `internal/*`.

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
- Colors are a tagged union: default, palette index (0–255), or RGB. The 16
  base palette entries are theme-provided.
- Lines carry flags (wrapped, prompt marker) needed for reflow and OSC 133.
- Scrollback is a ring buffer of lines; the primary screen can scroll into it,
  the alternate screen cannot.
- Modes live in one struct with explicit DEC/ANSI fields; mode queries
  (`DECRQM`) read from it.
- Damage is per-line dirty bits plus a cursor-dirty flag. Range-level damage
  rectangles can be added later without changing the interface.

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
- The UI may read snapshots under `s.mu`; it never holds the lock while
  shaping or drawing.
- PTY writes (input and replies) are serialized by one writer mutex so escape
  responses cannot interleave with keystrokes.
- Resize is ordered: update `vt` dimensions, then `pty.Setsize` (which raises
  `SIGWINCH` in the child), then invalidate renderer metrics.

## Rendering

Pipeline per frame:

1. **Read damage** under the session lock and repaint only damaged rows. (M2
   renders under the lock; M3 will snapshot rows and render outside it.)
2. **Draw backgrounds** for the row, resolving default, palette and RGB colors.
3. **Draw glyphs** from a bounded per-glyph mask cache, applying attributes and
   decorations.
4. **Draw the cursor** using the DECSCUSR style.
5. **Present** the resulting `image.RGBA` through Gio as one texture.

Synchronized output (DECSET 2026) is enforced by the UI damage watcher: frames
are coalesced while the mode is set, with a one-second safety timeout, and a
normal frame is scheduled as soon as the application resets it.

Reverse video (DECSCNM, mode 5) is a presentation state: the renderer swaps
each cell's resolved foreground and background, XORed with the cell's SGR 7
attribute (so a reversed cell in reverse-video mode looks normal), and uses the
default foreground as the row background. Changing the mode marks the screen
fully damaged.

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

- M2 uses Go Mono (`x/image/font/gofont/gomono`) parsed with
  `x/image/font/opentype`. Cell metrics come from the face; glyph masks are
  cached by `(text, cells)`.
- No shaping, fallback or ligatures yet. Missing glyphs render as Go Mono's
  tofu; M4 adds a fallback chain, shaping and color emoji.
- Attribute effects: bold brightens indexed colors and offsets a second glyph
  pass; reverse, conceal, faint, underline, strike and overline are applied.

## Input

- Encoding follows legacy xterm and honors application cursor keys. Modified
  keys use xterm modifier parameters; `modifyOtherKeys` and kitty keyboard
  encoding are M3.
- Mouse reporting supports X10, VT200, button-event and any-event modes with
  SGR (1006), UTF-8, urxvt and legacy encodings. Coordinates are cell-based;
  wheel and drag are reported. With mouse reporting off, the wheel scrolls the
  scrollback viewport.
- Focus events (DECSET 1004) are sent on key focus changes.
- Bracketed paste wraps clipboard data; Cmd+V reads the clipboard through Gio's
  asynchronous transfer API. An unsafe-paste warning is not implemented yet.
- Scrollback is navigated with the wheel, Shift+PageUp/PageDown and
  Shift+Home/End. Typing returns to the live screen.
- Text input arrives from Gio as `key.EditEvent` and is written to the PTY as
  committed text. A preedit overlay is M3.
- Keyboard events are routed to a focused tag. Each frame registers
  `event.Op` + `key.InputHintOp` + (when needed) `key.FocusCmd`, and drains
  events with `gtx.Event` using explicit filters for Tab/Return/arrows/function
  keys plus a catch-all for printable keys. Without the focus filter Gio drops
  `EditEvent` and the platform beeps on command keys.
- Cmd+Q / Cmd+W close the window; other Command shortcuts are not forwarded.

## Config

- TOML loaded from the user config directory or `-config`, decoded over
  defaults with strict unknown-field checking and validated.
- The theme sets the default foreground/background/cursor and the 16-color
  palette. `session.Config.Init` applies it to the screen before output is read.
- Font size, scrollback and `-e` are resolved in `cmd/term`; `vt` never reads
  config. Keybindings and hot reload are M4.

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

## Dependency policy

- `vt` stays dependency-light and pure Go. Permitted today: the standard
  library and `github.com/rivo/uniseg`. Adding a dependency there requires an
  ADR.
- App packages use `github.com/aymanbagabas/go-pty`, `gioui.org` and
  `golang.org/x/image`. cgo is confined as described in `CLAUDE.md`.
- Pin tool versions in `go.mod` once `go get -tool` is adopted (M0 follow-up).
