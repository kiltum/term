# Roadmap

Each milestone ends with a demoable state and a test suite that covers it.
Checklist items land with their `docs/PROTOCOL.md` row and tests.

## M0 — Foundations

- [x] Repository scaffolding: module, docs, CI, lint, Makefile
- [x] Architecture, testing, security docs and ADRs
- [ ] Pin tool versions via `go get -tool` (golangci-lint, gofumpt)
- [ ] CI green on macOS and Linux

## M1 — VT core (headless) — complete

- [x] DEC ANSI tokenizer state machine (CSI/OSC/DCS/APC), chunk-invariant
- [x] Screen model: cells, wide/continuation cells, grapheme clusters
- [x] C0/ESC/CSI cursor and editing commands
- [x] SGR: 16/256/truecolor, colon forms, underline styles, underline color
- [x] Modes: DECSET/DECRST, alt screen, DECSTBM, origin/insert/wrap
- [x] OSC dispatcher with policy events: title, palette, colors, cwd,
  hyperlinks, clipboard, notifications, shell integration
- [x] Terminal responses: DA1/DA2/DA3, DSR, DECRQM, DECRQSS, XTGETTCAP, XTVERSION
- [x] Scrollback ring buffer and damage tracking
- [x] Golden harness + `FuzzParser` + chunk-invariance fuzz
- [x] Headless conformance fixtures; parser benchmark ≥ 20 MB/s

Measured on an M4 (arm64): ASCII 112 MB/s, SGR 196 MB/s, OSC 141 MB/s,
UTF-8 21 MB/s; zero allocations on the ASCII/SGR/control hot paths.

**Exit:** met. `make test`, `make conformance`, `make fuzz-short` and
`make bench` are live, and every protocol behavior has a named test.

## M2 — Minimal app — implemented

- [x] `internal/pty` with `github.com/aymanbagabas/go-pty`
- [x] `internal/session` reader loop, write-back, resize
- [x] Gio window and event loop, keyboard input, IME commit text
- [x] Font loading and monochrome glyph mask cache (Go Mono, no fallback yet)
- [x] Render: backgrounds, glyphs, attributes, cursor styles (selection stub)
- [x] Window title from OSC 0/2, child exit handling

**Exit:** `make run` opens a window running the login shell. Window lifecycle,
PTY/session, input encoding and renderer pixels are covered by tests or smoke
runs. An interactive visual check of typing, `vim` and `htop` is the remaining
manual step before M3 sign-off.

## M3 — v1 protocol completeness (in progress)

- [x] Theme configuration (TOML colors + palette) and config file loading
- [x] Truecolor, 256-color and 16-color rendering with themes
- [x] Wide chars, emoji, combining marks, mode 2027
- [x] Underline color and single/double underline styles (curly/dotted/dashed
  currently drawn as single)
- [x] Mouse reporting: X10, VT200, button-event, any-event; SGR 1006, UTF-8,
  urxvt and legacy encodings; wheel and drag
- [x] Focus events (DECSET 1004)
- [x] Bracketed paste and Cmd+V clipboard paste
- [x] Synchronized output (DECSET 2026) with a one-second safety timeout
- [x] Scrollback viewport: wheel, Shift+PageUp/PageDown, Shift+Home/End
- [x] Cursor styles (DECSCUSR) and cursor blinking
- [ ] Selection, copy (Cmd+C), and copy-mode
- [ ] Unsafe-paste warning for multiline/control-character pastes
- [ ] Resize with reflow (resize currently preserves content without reflow)
- [ ] Kitty keyboard protocol and modifyOtherKeys encoding
- [ ] OSC 52 writes with policy, desktop notifications, bell feedback
- [ ] Remaining OSC set (50, 1337, images) and security policy wiring
- [x] Headless esctest2 harness (`tests/esctest2run`, `make esctest2`);
  baseline 526 passed / 41 known (xterm bugs) / 0 failed
- [x] Close the esctest2 clusters: DECRQM, DECRQSS, DECDSR, DECSCA selective
  erase, reverse-wrap, rectangular/column editing, X11 color spaces,
  DECSCL conformance, XTSAVE/XTRESTORE, window operations and title stack
- [ ] Selection and OSC 52 writes remain the notable protocol gaps
- [ ] vttest manual run; recorded benchmark suite

**Exit:** v1 release candidate. A single pane with modern protocol support and
no known protocol gaps in the matrix.

## M4 — Post-v1

- [ ] Tabs and splits, window management, keybinding engine with profiles
- [ ] Search in scrollback; copy mode (vi-style)
- [ ] Font fallback, ligatures, Nerd Font glyphs, color emoji
- [ ] Images: kitty graphics, sixel, iTerm2 inline images
- [ ] Title stack, pointer shapes (OSC 22), OSC 50 fonts
- [ ] Config reload, themes import (iTerm2 `.itermcolors`, Ghostty themes)
- [ ] Accessibility: VoiceOver, high contrast, reduced motion
- [ ] Linux port; packaging and notarized releases

## Performance budgets

| Metric | Target |
|---|---|
| Cold start | < 100 ms |
| Input latency p99 | < 10 ms |
| Frame rate | 120 Hz capable, idle = no redraw |
| Parser | ≥ 20 MB/s |
| RSS with 10k scrollback | < 200 MB |
