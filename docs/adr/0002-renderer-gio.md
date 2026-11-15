# 0002. Use Gio as the v1 windowing and rendering backend

- Status: accepted
- Date: 2026-11-14

> **Implementation note (2026-11-15):** Gio owns the window, event loop and
> presentation, but the grid is rendered by a software frame buffer in
> `internal/render`. See ADR 0005 for that refinement.

## Context

The renderer must present a grid of glyphs at 120 Hz on macOS first, and
eventually on Linux. Options were Gio, GLFW + OpenGL, native Metal via cgo, and
WebGPU bindings. The `vt` core is backend-agnostic (ADR 0001), so this choice is
reversible at the cost of one backend implementation.

## Decision

Use `gioui.org` for the v1 window, event loop and GPU presentation.

- It uses Metal on macOS, Direct3D on Windows and OpenGL/Vulkan on Linux, so the
  deprecated macOS OpenGL path is avoided.
- It is shipped in production by Tailscale on macOS, which is meaningful
  evidence of stability.
- Its text stack already uses `go-text/typesetting` for shaping and fallback.

Rendering stays behind `internal/render.Renderer`; no Gio type crosses that
boundary.

## Consequences

- Fast path to a working cross-platform window with input, clipboard and
  accessibility hooks.
- Gio is not a raw GPU API; the glyph atlas is composed from image ops rather
  than custom shaders. We will measure frame times and keep a damage-driven path
  so only dirty rows are redrawn.
- If the atlas becomes the bottleneck, a Metal backend can replace
  `internal/render/gio` without touching session or `vt`.

## Alternatives considered

- **GLFW + OpenGL:** mature bindings and full shader control, but macOS OpenGL
  is deprecated and we would own all shaping, fallback, IME and chrome.
- **Native Metal (cgo):** best macOS performance and future-proofing, but
  macOS-only and substantially more code before a first frame.
- **WebGPU:** modern API, immature Go bindings and thin documentation; too much
  risk for v1.
