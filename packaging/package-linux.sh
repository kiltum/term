#!/usr/bin/env bash
# Build .deb and .rpm packages for Linux with nfpm.
#
# Two independent packages are produced per architecture:
#   term-headless  static core/worker/SSH-proxy/control CLI (no runtime deps)
#   term           Gio UI (built only on a Linux host with the X11/Wayland/EGL
#                  development packages; see docs/LINUX.md)
#
# Inputs (environment, normally set by the Makefile):
#   VERSION COMMIT BUILD_DATE  build identity
#   BIN_DIR                    directory holding linux-<arch>/term[-headless]
#   OUT_DIR                    package output directory (default dist/linux)
#   UI                         1 includes the Gio UI package when its binary
#                              exists; 0 (default) builds headless packages only
#   FORMATS                    "deb rpm" (default), or one of them
#   LINUX_ARCHS                architectures to package (default "amd64 arm64")
#   NFPM                       nfpm executable (default: PATH)
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$root"

NFPM=${NFPM:-nfpm}
command -v "$NFPM" >/dev/null 2>&1 || {
	echo "nfpm not found: run 'make tools' once" >&2
	exit 1
}

VERSION=${VERSION:-dev}
BIN_DIR=${BIN_DIR:-bin}
OUT_DIR=${OUT_DIR:-dist/linux}
UI=${UI:-0}
FORMATS=${FORMATS:-"deb rpm"}
LINUX_ARCHS=${LINUX_ARCHS:-"amd64 arm64"}
MAINTAINER=${MAINTAINER:-"Viacheslav Kaloshin <kiltum@kiltum.tech>"}
HOMEPAGE=${HOMEPAGE:-"https://github.com/kiltum/term"}

# Debian and RPM do not allow a dash in the upstream version; split the git
# describe suffix into a release and use dots inside it. A pre-release or dirty
# suffix is prefixed with "~" so it sorts below the final release in Debian
# (1.0.0-~rc.4 < 1.0.0-1), and RPM 4.10+ gives "~" the same ordering.
v=${VERSION#v}
case "$v" in
	*-*) base=${v%%-*}; rel="~${v#*-}" ;;
	*) base=$v; rel=1 ;;
esac
[ -n "$base" ] || base=0.0.0
[ -n "$rel" ] || rel=1
rel=$(printf '%s' "$rel" | tr '-' '.')

rpm_arch() {
	case "$1" in
		amd64) echo x86_64 ;;
		arm64) echo aarch64 ;;
		*) echo "$1" ;;
	esac
}

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$OUT_DIR"

# UI runtime dependencies. The direct X11/Wayland/EGL libraries come from Gio's
# pkg-config entries; libc/glibc and the Wayland/EGL drivers follow the binary.
deb_ui_depends='
      - libc6
      - libx11-6
      - libx11-xcb1
      - libxcb1
      - libxkbcommon0
      - libxkbcommon-x11-0
      - libxcursor1
      - libxfixes3
      - libwayland-client0
      - libwayland-cursor0
      - libwayland-egl1
      - libegl1'
rpm_ui_depends='
      - glibc
      - libX11
      - libX11-xcb
      - libxcb
      - libxkbcommon
      - libxkbcommon-x11
      - libXcursor
      - libXfixes
      - libwayland-client
      - libwayland-cursor
      - libwayland-egl
      - mesa-libEGL'

ui_contents() {
	local size
	for size in 16 24 32 48 64 128 256 512; do
		printf '  - src: icon/platform/hicolor/%sx%s/apps/terminal.png\n    dst: /usr/share/icons/hicolor/%sx%s/apps/term.png\n    file_info:\n      mode: 0644\n' \
			"$size" "$size" "$size" "$size"
	done
	cat <<'CONTENTS'
  - src: packaging/linux/term.desktop
    dst: /usr/share/applications/term.desktop
    file_info:
      mode: 0644
  - src: LICENSE
    dst: /usr/share/doc/term/LICENSE
    file_info:
      mode: 0644
CONTENTS
}

write_ui_config() {
	local arch=$1
	cat <<UI_CONFIG
name: term
arch: ${arch}
platform: linux
version: "${base}"
release: "${rel}"
section: utils
priority: optional
maintainer: "${MAINTAINER}"
vendor: "Viacheslav Kaloshin"
homepage: "${HOMEPAGE}"
license: MIT
description: |
  GPU-accelerated terminal emulator. Includes the local core and pane workers,
  so a single installation provides the window, shell sessions and the
  headless control CLI.
contents:
  - src: ${BIN_DIR}/linux-${arch}/term
    dst: /usr/bin/term
    file_info:
      mode: 0755
$(ui_contents)
overrides:
  deb:
    depends:${deb_ui_depends}
    recommends:
      - term-headless
  rpm:
    depends:${rpm_ui_depends}
    recommends:
      - term-headless
UI_CONFIG
}

write_headless_config() {
	local arch=$1
	cat <<HEADLESS_CONFIG
name: term-headless
arch: ${arch}
platform: linux
version: "${base}"
release: "${rel}"
section: utils
priority: optional
maintainer: "${MAINTAINER}"
vendor: "Viacheslav Kaloshin"
homepage: "${HOMEPAGE}"
license: MIT
description: |
  Headless terminal core for term: session and pane workers, the SSH remote
  proxy and the ls/ctl/mcp control CLIs. Statically linked; no X11, Wayland or
  desktop libraries required.
contents:
  - src: ${BIN_DIR}/linux-${arch}/term-headless
    dst: /usr/bin/term-headless
    file_info:
      mode: 0755
  - src: LICENSE
    dst: /usr/share/doc/term-headless/LICENSE
    file_info:
      mode: 0644
HEADLESS_CONFIG
}

packaged=0
for format in $FORMATS; do
	case "$format" in
		deb|rpm) ;;
		*) echo "unsupported package format: $format" >&2; exit 2 ;;
	esac

	for arch in $LINUX_ARCHS; do
		headless=${BIN_DIR}/linux-${arch}/term-headless
		if [ -f "$headless" ]; then
			config=${tmp}/term-headless-${arch}.yaml
			write_headless_config "$arch" >"$config"
			if [ "$format" = rpm ]; then
				target=${OUT_DIR}/term-headless-${base}-${rel}.$(rpm_arch "$arch").rpm
			else
				target=${OUT_DIR}/term-headless_${base}-${rel}_${arch}.deb
			fi
			"$NFPM" package --config "$config" --packager "$format" --target "$target"
			echo "package: $target"
			packaged=$((packaged + 1))
		else
			echo "skip: $headless is missing (run 'make linux')" >&2
		fi

		ui=${BIN_DIR}/linux-${arch}/term
		if [ "$UI" = 1 ] && [ -f "$ui" ]; then
			config=${tmp}/term-${arch}.yaml
			write_ui_config "$arch" >"$config"
			if [ "$format" = rpm ]; then
				target=${OUT_DIR}/term-${base}-${rel}.$(rpm_arch "$arch").rpm
			else
				target=${OUT_DIR}/term_${base}-${rel}_${arch}.deb
			fi
			"$NFPM" package --config "$config" --packager "$format" --target "$target"
			echo "package: $target"
			packaged=$((packaged + 1))
		fi
	done
done

if [ "$packaged" -eq 0 ]; then
	echo "no packages built: build a Linux binary first (make linux; make linux-ui on Linux)" >&2
	exit 1
fi
