#!/bin/sh
# Regenerate the app-icon assets from terminal-icon-1024.png.
#
# macOS lays app icons out on a 1024x1024 canvas with the artwork plate
# occupying 824x824, centered: 100 transparent pixels on every side. The Dock
# renders the canvas, so edge-to-edge artwork looks visibly larger than other
# applications. Every raster size below keeps that ratio rather than scaling an
# already-padded bitmap, which keeps the 16/24/32 px icons sharp.
#
# Requires ImageMagick (`brew install imagemagick`). The .icns step also needs
# macOS `iconutil`; without it the PNG and .ico assets are still regenerated.
#
# Usage: ./icon/generate.sh

set -eu

cd "$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)"

src=terminal-icon-1024.png
canvas=1024
plate=824

[ -f "$src" ] || { echo "icon: missing $src" >&2; exit 1; }
command -v magick >/dev/null 2>&1 || { echo "icon: ImageMagick 'magick' not found" >&2; exit 1; }

# render SIZE PATH renders the plate at the platform ratio, centered on a
# transparent SIZE canvas.
render() {
	size=$1
	out=$2
	content=$(( (size * plate + canvas / 2) / canvas ))
	mkdir -p "$(dirname -- "$out")"
	magick "$src" -filter Lanczos -resize "${content}x${content}" \
		-background none -gravity center -extent "${size}x${size}" -strip "PNG32:$out"
}

for size in 1024 512 256 128 64 48 32 16; do
	render "$size" "png/terminal-$size.png"
done

for size in 16 24 32 48 64 128 256 512; do
	render "$size" "platform/hicolor/${size}x${size}/apps/terminal.png"
done

magick png/terminal-16.png \
	platform/hicolor/24x24/apps/terminal.png \
	png/terminal-32.png \
	png/terminal-48.png \
	png/terminal-64.png \
	png/terminal-128.png \
	png/terminal-256.png \
	-strip platform/terminal.ico

if command -v iconutil >/dev/null 2>&1; then
	tmp=$(mktemp -d "${TMPDIR:-/tmp}/term-icon.XXXXXX")
	trap 'rm -rf "$tmp"' EXIT
	iconset="$tmp/term.iconset"
	mkdir -p "$iconset"
	render 16 "$iconset/icon_16x16.png"
	render 32 "$iconset/icon_16x16@2x.png"
	render 32 "$iconset/icon_32x32.png"
	render 64 "$iconset/icon_32x32@2x.png"
	render 128 "$iconset/icon_128x128.png"
	render 256 "$iconset/icon_128x128@2x.png"
	render 256 "$iconset/icon_256x256.png"
	render 512 "$iconset/icon_256x256@2x.png"
	render 512 "$iconset/icon_512x512.png"
	render 1024 "$iconset/icon_512x512@2x.png"
	iconutil -c icns "$iconset" -o platform/terminal.icns
else
	echo "icon: iconutil not found; left platform/terminal.icns unchanged" >&2
fi
