# term

A GPU-accelerated terminal emulator written in Go, targeting macOS first.

> **Status: pre-alpha.** The headless VT core (M1) is complete: parser, screen
> model, SGR/colors, modes, OSC/DCS handlers, scrollback, damage tracking,
> golden tests and fuzzing. The Gio application (M2) is next; there is no
> window yet. See [docs/ROADMAP.md](docs/ROADMAP.md).

## Goals

- Complete modern protocol support: truecolor/256/16 colors, wide chars and
  emoji, styled underlines, OSC 4/7/8/10/11/12/52/133/1337, synchronized output,
  mouse reporting, bracketed paste, focus events, scrollback.
- A headless, reusable `vt` core that passes `vttest` and `esctest`.
- A native-feeling macOS app; Linux next.
- Smooth 120 Hz rendering with damage tracking.

## Requirements

- Go 1.27+
- macOS 13+ (Apple silicon or Intel)

## Build

```sh
make build
./bin/term --version
```

## Docs

- [Architecture](docs/ARCHITECTURE.md)
- [Protocol support](docs/PROTOCOL.md)
- [Testing](docs/TESTING.md)
- [Security model](docs/SECURITY.md)
- [Roadmap](docs/ROADMAP.md)

## License

MIT — see [LICENSE](LICENSE).
