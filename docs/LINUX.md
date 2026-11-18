# Linux

The core, workers, renderer, input, control plane, MCP server and Gio client
build and run on Linux. macOS remains the packaged distribution; Linux has no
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
make build
./bin/term -version
./bin/term                 # X11 or Wayland session
```

Headless and remote workflows work without a display:

```sh
./bin/term ctl new --name build
./bin/term ctl send 1 1 'make test' --enter
./bin/term mcp             # stdio MCP server
./bin/term __remote-proxy  # used by `term attach --ssh` from another machine
```

The proxy and core/worker roles are pure Go apart from the client/ui package
that the single binary still links. A dedicated `term-server` package is a
planned follow-up.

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
