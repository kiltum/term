# Linux

The core, workers, renderer, input, control plane, MCP server and Gio client
build and run on Linux. A **static `term-headless`** binary contains the core,
workers, SSH proxy and the `ls`/`ctl`/`mcp` CLIs without Gio, X11/Wayland or
desktop libraries, so a server host can be prepared with one file. macOS remains the packaged distribution; Linux has no
`.deb`/AppImage yet.

## Requirements

- Go 1.27.3+ (the version in `go.mod`).
- A C toolchain and the X11/Wayland/EGL development packages for Gio.

Ubuntu 24.04:

```sh
sudo apt-get install -y build-essential pkg-config \
  libx11-dev libx11-xcb-dev libxkbcommon-dev libxkbcommon-x11-dev \
  libwayland-dev libxcb1-dev libxcb-randr0-dev libxcb-shape0-dev \
  libxcb-xfixes0-dev libxcb-sync-dev libxcb-present-dev \
  libxcb-xinerama0-dev libxcb-xinput-dev libxcb-xkb-dev \
  libxcb-render-util0-dev libxcb-shm0-dev libxcursor-dev \
  libxfixes-dev libxi-dev libxrandr-dev libxrender-dev \
  libegl1-mesa-dev libgles2-mesa-dev libgl1-mesa-dev \
  libvulkan-dev libdrm-dev libgbm-dev
```

## Build and run

```sh
make tools   # once, for make/lint/fmt: pinned golangci-lint, gofumpt, goimports
make build
./bin/term -version
./bin/term                 # X11 or Wayland session
./bin/term-headless -version
```

Cross-build the server companion from any machine:

```sh
make linux                                # bin/linux-amd64/ and bin/linux-arm64/
make linux LINUX_ARCHS=arm64              # just bin/linux-arm64/term-headless
```

Copy that file to the server as `term-headless`; no Go toolchain or desktop
libraries are needed there. The GUI client then uses it by default:

```sh
term attach --ssh user@server
term ls --ssh user@server
# override if installed elsewhere:
term attach --ssh user@server --remote-term /opt/term/term-headless
```

Headless and remote workflows work without a display:

```sh
./bin/term-headless ctl new --name build
./bin/term-headless ctl send 1 1 'make test' --enter
./bin/term-headless mcp             # stdio MCP server
./bin/term-headless __remote-proxy  # used by `term attach --ssh`
```

The headless binary is built with `CGO_ENABLED=0`, is statically linked and
`go list -deps` contains no Gio packages. The GUI binary still provides the
same hidden roles for local development.

## Verification without a desktop

Xvfb can exercise the real client path:

```sh
Xvfb :99 -screen 0 1200x800x24 &
DISPLAY=:99 LIBGL_ALWAYS_SOFTWARE=1 ./bin/term
DISPLAY=:99 xdotool search --name term
```

Capture with `xwd -id <window> | convert xwd:- png:out.png` — ImageMagick's
`import` may produce a black image with direct GL rendering even when the
window is correct.

CI runs `go vet ./...`, `go test -race ./...` and `go build ./...` on Ubuntu
after installing the packages above.

## Linux gaps

- Platform effects are still macOS-only: notifications, confirmation dialogs,
  text prompts (including scrollback search), URL opening, the app icon and
  the physical-key chord monitor report unsupported/no-op. Plain clipboard
  copy/paste and OSC 52 write policy without a prompt still work.
- Color emoji rasterisation is not implemented; the fallback chain renders
  monochrome glyphs.
- Window opacity is a macOS window property; padding, theme, tab bar,
  background images and per-pane fonts work.
- No desktop packaging, autostart entry or tray integration yet.
