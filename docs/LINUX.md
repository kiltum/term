# Linux

The core, workers, renderer, input, control plane, MCP server and Gio client
build and run on Linux. A **static `term-headless`** binary contains the core,
workers, SSH proxy and the `ls`/`ctl`/`mcp` CLIs without Gio, X11/Wayland or
desktop libraries, so a server host can be prepared with one file. Linux
`.deb`/`.rpm` packages are available for both the headless companion and the
Gio UI (the UI package must be built on Linux).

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

Arch Linux (x86_64, tested with Hyprland):

```sh
sudo pacman -S --needed base-devel go git pkgconf \
  libx11 libxcb libxkbcommon libxkbcommon-x11 \
  wayland libxcursor libxfixes libxi libxrandr libxrender \
  xcb-util-renderutil mesa libglvnd libdrm \
  vulkan-headers vulkan-icd-loader
```

`vulkan-headers` is required even when building the OpenGL fallback: Gio's
Vulkan backend includes `vulkan/vulkan.h` at compile time. `make tools` installs
the pinned Go tools (including `nfpm`) into `GOBIN`/`GOPATH/bin`; on Arch no
separate package is needed for them.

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
libraries are needed there.

The GUI client then uses it by default:

```sh
term attach --ssh user@server
term ls --ssh user@server
# override if installed elsewhere:
term attach --ssh user@server --remote-term /opt/term/term-headless
```

## Packages

`make tools` installs the pinned `nfpm` packager. Then:

```sh
UI=0 make linux-packages     # headless only; works from any machine
make linux-packages          # on Linux: headless + the Gio UI for this host
make deb                     # one format only
make rpm
make dist                    # macOS zip + Linux packages together
LINUX_ARCHS=amd64 make deb   # a single architecture
```

Artifacts land in `dist/linux/` (a final release uses release `1`; an
`-rc.N` or dirty build gets `~` so it sorts below the final, for example
`term-headless_1.0.0-~rc.4_amd64.deb`):

```text
term-headless_<version>-1_amd64.deb    term-headless-<version>-1.x86_64.rpm
term_<version>-1_amd64.deb             term-<version>-1.x86_64.rpm
```

Architecture names follow the binary: `amd64`/`x86_64` and `arm64`/`aarch64`.

Install on Debian/Ubuntu (add `_arm64` instead of `_amd64` on arm64):

```sh
sudo apt install ./term-headless_*_amd64.deb
sudo apt install ./term_*_amd64.deb ./term-headless_*_amd64.deb   # desktop
```

On Fedora/openSUSE (use `aarch64` instead of `x86_64` on arm64):

```sh
sudo dnf install ./term-headless-*.x86_64.rpm
sudo dnf install ./term-*.x86_64.rpm ./term-headless-*.x86_64.rpm
```

The headless package is a single static `/usr/bin/term-headless` and has no
runtime dependencies. The UI package installs `/usr/bin/term`, a desktop entry
and hicolor icons, and depends on the X11/Wayland/EGL runtime libraries
(`libx11-6`, `libxkbcommon-x11-0`, `libwayland-client0`, `libwayland-egl1`,
`libegl1`, …; RPM names `libX11`, `libxkbcommon-x11`, `mesa-libEGL`, …).
`term-headless` is only a recommendation: the UI binary contains its own local
core, and the headless package is what a server host needs.

The UI package is only built where `make linux-ui` can succeed: a Linux host
with the development packages listed above. It is included only when `UI=1`
and the Linux `term` binary exists; `UI=0` builds headless packages only, even
if a stale UI binary happens to be present. Cross-building cgo for Linux from
macOS is not supported; build headless packages there with `UI=0`. Headless and
remote workflows work without a display:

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
- No autostart entry, tray integration or AppImage yet. `.deb`/`.rpm` packages
  exist for the headless companion and (on a Linux build host) the UI.
