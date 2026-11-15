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
      │ internal/render   │──► internal/render/gio ──► Metal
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
| `internal/render` | `Renderer` interface, damage model, glyph atlas, run cache | PTY, config |
| `internal/render/gio` | Gio window, textures, draw calls | `vt` internals |
| `internal/input` | keyboard/mouse protocols, IME composition, keymap dispatch | PTY, renderer |
| `internal/ui` | windows, focus, tabs/splits (v2), menus | `vt` internals |
| `internal/config` | TOML schema, defaults, validation, themes | UI, `vt` |
| `internal/platform` | cgo, macOS APIs, clipboard, notifications | `vt` |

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

1. **Snapshot** dirty rows under the session lock into a reusable buffer.
2. **Coalesce** adjacent cells with equal attributes into runs.
3. **Shape** each run if the font requires complex shaping; cache by
   `(text, style, font revision, features)`.
4. **Rasterize** missing glyphs into the atlas (LRU, bounded by megabytes).
5. **Draw** backgrounds, glyphs, decorations, selection, cursor.
6. **Present** only when the dirty set is non-empty or the cursor blinked.

Synchronized output (DECSET 2026) suppresses presentation and accumulates
damage until the application resets the mode; there is a safety timeout so a
crashed app cannot freeze the display.

Renderer interface (sketch):

```go
type Frame struct {
	Cols, Rows int
	Cursor     Cursor
	Rows       []Row
	Selection  *Selection
	Palette    *Palette
}

type Renderer interface {
	Resize(pxW, pxH, cellW, cellH int) error
	Draw(f Frame) error
}
```

The interface is backend-agnostic; `internal/render/gio` implements it in v1.
A Metal backend can be added later without touching session or `vt`.

### Text and fonts

- `go-text/typesetting` for font parsing and shaping; rasterize glyphs with
  `x/image/font/opentype` (or the typesetting rasterizer) into the atlas.
- Font fallback chain resolved per missing codepoint and cached.
- Color emoji glyphs are rasterized from COLR/CBDT/sbix tables and cached as
  images, not masks.
- Ligatures are a shaping-cache feature; they must not change cell widths.

## Input

- Encoding depends on negotiated protocols: legacy xterm, `modifyOtherKeys`,
  and the kitty keyboard protocol. Negotiation state is read from the screen's
  mode snapshot at encode time.
- Mouse reporting supports X10, button-event, any-event, UTF-8 and SGR (1006)
  encodings; SGR is preferred.
- Bracketed paste wraps pasted data; an unsafe-paste check can intercept
  multiline/control-character pastes.
- IME preedit is rendered as an overlay by the UI; committed text is encoded as
  text input, not key events.

## Config

- TOML, decoded into a typed struct with defaults and validation.
- The config layer emits a resolved `Config` consumed by UI/render/input; `vt`
  never reads config.
- Themes map the 16 ANSI colors, foreground, background, cursor and selection.
- Reload is v2.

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

## Dependency policy

- `vt` stays dependency-light and pure Go. Permitted today: stdlib,
  `github.com/rivo/uniseg`, `github.com/charmbracelet/x/ansi`. Adding a
  dependency there requires an ADR.
- App packages may use UI/font/PTY libraries; cgo is confined as described in
  `CLAUDE.md`.
- Pin tool versions in `go.mod` once `go get -tool` is adopted (M1).
