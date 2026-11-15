# term

A GPU-accelerated terminal emulator written in Go, targeting macOS first.

> **Status: early alpha.** M2 is in place: `make run` opens a Gio window running
> your login shell, with the headless VT core behind a PTY. Rendering is a
> software frame buffer with a Go Mono glyph cache. Mouse reporting, scrollback
> UI, config, tabs and clipboard are M3+. See [docs/ROADMAP.md](docs/ROADMAP.md).

## Goals

- Complete modern protocol support: truecolor/256/16 colors, wide chars and
  emoji, styled underlines, OSC 4/7/8/10/11/12/52/133/1337, synchronized output,
  mouse reporting, bracketed paste, focus events, scrollback.
- A headless, reusable `vt` core that passes `vttest` and `esctest`.
- A native-feeling macOS app; Linux next.
- Smooth 120 Hz rendering with damage tracking.

## Requirements

- Go 1.27+
- macOS 13+ (Apple silicon or Intel) with the Xcode command-line tools (cgo)
- Linux is next; the VT core, session and renderer are portable

## Build and run

```sh
make build
./bin/term --version
make run                # login shell
./bin/term -e 'vim'     # arbitrary command
./bin/term -font-size 16
TERM_DEBUG=1 make run   # event-loop debug logging
```

## Docs

- [Architecture](docs/ARCHITECTURE.md)
- [Protocol support](docs/PROTOCOL.md)
- [Testing](docs/TESTING.md)
- [Security model](docs/SECURITY.md)
- [Roadmap](docs/ROADMAP.md)

## License

MIT — see [LICENSE](LICENSE).
