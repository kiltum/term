# Archived design documents

Files here are historical references, not the live contract.

- [ARCHITECTURE-v1-in-process.md](ARCHITECTURE-v1-in-process.md) — the v1
  single-process architecture: Gio UI owning sessions, one parser goroutine per
  pane, in-process `vt.Screen` and renderer. Archived when M6 moved the target
  to a headless core, pane workers and UI clients. It remains useful for the
  parser, renderer, snapshot, image and config details that M6 reuses.
- ADRs stay in [../adr/](../adr/) because they record decisions in order, not
  current implementation state. Do not move or rewrite them.

Archiving is not deletion. A file belongs here when a current document has
superseded it. Keep the archived text unchanged except for a short header that
names the replacement and the archive date.
