# 0001. Keep the terminal core headless and pure

- Status: accepted
- Date: 2026-11-14

## Context

A terminal emulator's difficult part is not the window; it is the VT protocol:
parsing escape sequences and maintaining a screen model that matches what
applications expect. That logic is easy to entangle with rendering, PTYs and
platform APIs, and once entangled it becomes hard to test exhaustively.

We also want to publish or reuse the core later without dragging a GPU stack
into another project.

## Decision

`vt` is a standalone package that:

- parses bytes and mutates an in-memory screen,
- returns reply bytes for terminal queries,
- imports no UI, OS, `time`, `net` or goroutine code,
- is called from exactly one goroutine at a time.

All effects — PTY I/O, clipboard, notifications, rendering — live in
`internal/session`, `internal/render` and `internal/platform`.

## Consequences

- The core is deterministic, fuzzable, and testable with byte-script golden
  tests. Conformance work does not need a window.
- Reuse outside this repo is possible without pulling in cgo.
- The session must copy state across the boundary and must explicitly forward
  responses to the PTY.
- Some optimizations (e.g. drawing directly from parser state) are impossible;
  this is accepted in exchange for testability.

## Alternatives considered

- **Emulator embedded in the renderer:** fewer copies, but untestable without a
  GPU and impossible to fuzz deterministically.
- **Third-party VT library:** faster to start, but we would inherit its protocol
  gaps and its model of colors, graphemes and OSC policy — the exact areas this
  project wants to control.
