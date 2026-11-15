# 0004. macOS first, with platform glue isolated

- Status: accepted
- Date: 2026-11-14

## Context

The primary user and development machine is macOS. Cross-platform work
multiplies the surface area in every milestone: PTY APIs, font fallback, GPU
backends, input conventions and CI. iTerm2 and Ghostty both started on a single
platform and expanded later.

## Decision

v1 ships on macOS (Apple silicon and Intel). Platform-specific code is confined
to `internal/platform` and `internal/render/<backend>`; `vt` and `internal/session`
stay portable. CI runs Linux tests to keep the portable layers honest, and Linux
is the next target after v1.

## Consequences

- Faster milestones and a coherent native experience on the target platform.
- Portable layers must not accidentally depend on macOS, which the Linux CI job
  enforces.
- Windows is explicitly out of scope for v1; the PTY abstraction should still be
  chosen so ConPTY can be added later (`go-pty` provides this).

## Alternatives considered

- **macOS + Linux from day one:** valuable, but roughly doubles platform work in
  every milestone.
- **All three including Windows:** terminal-grade Windows support (ConPTY, input,
  fonts, GPU) is a project of its own.
