# term

A GPU-accelerated terminal emulator written in Go, targeting macOS first.

> **Status: v1 release candidate.** M2 is complete and M3 is nearly done:
> TOML configuration and themes, mouse reporting, focus events, clipboard paste,
> scrollback, synchronized output, cursor blinking, the full DECRQSS/DECDSR
> report set, rectangular and column editing, X11 color spaces, DECSCL
> conformance, xterm window operations, selection and Cmd+C copy, reflow on
> resize (including saved cursors), scrollback search, kitty/modifyOtherKeys
> encoding, OSC 52 policy, notifications, bell and the unsafe-paste warning are
> implemented. The headless esctest2 baseline is
> 526 passed, 41 known xterm bugs, 0 failed, and vttest screen features pass.
> Remaining before release: recorded benchmarks and release packaging. See
> [docs/ROADMAP.md](docs/ROADMAP.md).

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
./bin/term -config ./config.example.toml
TERM_DEBUG=1 make run   # event-loop debug logging
```

## Configuration

Copy [config.example.toml](config.example.toml) to
`~/Library/Application Support/term/config.toml` (macOS) or
`~/.config/term/config.toml` (Linux). It sets font size, scrollback, and the
default foreground/background/cursor plus the 16-color palette. `-font-size`
and `-config` override it.

## Docs

- [Architecture](docs/ARCHITECTURE.md)
- [Protocol support](docs/PROTOCOL.md)
- [Testing](docs/TESTING.md)
- [Security model](docs/SECURITY.md)
- [Roadmap](docs/ROADMAP.md)

## License

MIT — see [LICENSE](LICENSE).
