#!/bin/sh
# Build a universal macOS .app bundle and a distributable zip.
#
# Usage: make package
# Environment overrides: VERSION, COMMIT, BUILD_DATE, BUNDLE_ID, BUILD_NUMBER,
# MACOS_MIN, ARCHS, OUT_DIR, DIAG. The bundle is unsigned; run `make sign` and
# `make notarize` with an Apple Developer identity for distribution. DIAG=1
# enables SIGUSR1 hang dumps (make local does this).

set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$root"

version=${VERSION:-$(git describe --tags --dirty 2>/dev/null || echo dev)}
commit=${COMMIT:-$(git rev-parse --short HEAD 2>/dev/null || echo unknown)}
if [ -z "${BUILD_DATE:-}" ]; then
	if [ -n "${SOURCE_DATE_EPOCH:-}" ]; then
		BUILD_DATE=$(date -u -r "$SOURCE_DATE_EPOCH" '+%Y-%m-%dT%H:%M:%SZ' 2>/dev/null || date -u -d "@$SOURCE_DATE_EPOCH" '+%Y-%m-%dT%H:%M:%SZ')
	else
		BUILD_DATE=$(date -u '+%Y-%m-%dT%H:%M:%SZ')
	fi
fi
bundle_id=${BUNDLE_ID:-dev.kiltum.term}
build_number=${BUILD_NUMBER:-1}
min_macos=${MACOS_MIN:-${MACOSX_DEPLOYMENT_TARGET:-13.0}}
out=${OUT_DIR:-dist}
archs=${ARCHS:-"arm64 amd64"}
go_cmd=${GO:-go}

# The cgo link step takes the host macOS version as its deployment target when
# this is unset, which makes the bundle refuse to start on older systems. Keep
# the binaries and LSMinimumSystemVersion on the same version, and pass the
# flag to the C compiler too: the Go build cache does not key on
# MACOSX_DEPLOYMENT_TARGET alone.
export MACOSX_DEPLOYMENT_TARGET=$min_macos
case " ${CGO_CFLAGS:-} " in
	*" -mmacosx-version-min="*) ;;
	*) CGO_CFLAGS="${CGO_CFLAGS:-} -mmacosx-version-min=$min_macos" ;;
esac
case " ${CGO_LDFLAGS:-} " in
	*" -mmacosx-version-min="*) ;;
	*) CGO_LDFLAGS="${CGO_LDFLAGS:-} -mmacosx-version-min=$min_macos" ;;
esac
export CGO_CFLAGS CGO_LDFLAGS

# CFBundleShortVersionString must be numeric: v1.0.0-rc.1 -> 1.0.0.
plist_version=${version#v}
plist_version=${plist_version%%-*}
case $plist_version in
	[0-9]*.[0-9]*.[0-9]*) ;;
	*) plist_version=0.0.0 ;;
esac

ldflags="-X github.com/kiltum/term/internal/version.Version=$version -X github.com/kiltum/term/internal/version.Commit=$commit -X github.com/kiltum/term/internal/version.Date=$BUILD_DATE"
if [ "${DIAG:-}" = 1 ]; then
	ldflags="$ldflags -X github.com/kiltum/term/internal/diag.Enabled=1 -X github.com/kiltum/term/internal/version.Diagnostics=1"
fi

tmp=$(mktemp -d "${TMPDIR:-/tmp}/term-package.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

mkdir -p "$out"
binaries=''
glbinaries=''
headlessbinaries=''
for arch in $archs; do
	printf 'building darwin/%s\n' "$arch" >&2
	CGO_ENABLED=1 GOOS=darwin GOARCH="$arch" \
		"$go_cmd" build -trimpath -ldflags "$ldflags" -o "$tmp/term-$arch" ./cmd/term
	binaries="$binaries $tmp/term-$arch"
	# OpenGL fallback for VMs without Metal; term execs it on demand.
	CGO_ENABLED=1 GOOS=darwin GOARCH="$arch" \
		"$go_cmd" build -trimpath -tags nometal -ldflags "$ldflags" -o "$tmp/term-gl-$arch" ./cmd/term
	glbinaries="$glbinaries $tmp/term-gl-$arch"
	# CLI companion linked into PATH by `term install-cli`.
	CGO_ENABLED=0 GOOS=darwin GOARCH="$arch" \
		"$go_cmd" build -trimpath -ldflags "$ldflags" -o "$tmp/term-headless-$arch" ./cmd/term-headless
	headlessbinaries="$headlessbinaries $tmp/term-headless-$arch"
done
# shellcheck disable=SC2086
if [ "$(printf '%s\n' $binaries | wc -l | tr -d ' ')" -gt 1 ]; then
	lipo -create $binaries -output "$tmp/term"
	lipo -create $glbinaries -output "$tmp/term-gl"
	lipo -create $headlessbinaries -output "$tmp/term-headless"
else
	cp "$(printf '%s\n' $binaries | head -n 1)" "$tmp/term"
	cp "$(printf '%s\n' $glbinaries | head -n 1)" "$tmp/term-gl"
	cp "$(printf '%s\n' $headlessbinaries | head -n 1)" "$tmp/term-headless"
fi

app="$out/term.app"
rm -rf "$app"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
cp "$tmp/term" "$app/Contents/MacOS/term"
cp "$tmp/term-gl" "$app/Contents/MacOS/term-gl"
cp "$tmp/term-headless" "$app/Contents/MacOS/term-headless"
chmod +x "$app/Contents/MacOS/term" "$app/Contents/MacOS/term-gl" "$app/Contents/MacOS/term-headless"
cp icon/platform/terminal.icns "$app/Contents/Resources/AppIcon.icns"
# One-command hang report for a tester who only has the app.
cp scripts/term-hang-report.sh "$app/Contents/Resources/term-hang-report.sh"
chmod +x "$app/Contents/Resources/term-hang-report.sh"
printf 'APPL????' >"$app/Contents/PkgInfo"
sed \
	-e "s|__BUNDLE_ID__|$bundle_id|g" \
	-e "s|__VERSION__|$plist_version|g" \
	-e "s|__BUILD__|$build_number|g" \
	-e "s|__MIN_MACOS__|$min_macos|g" \
	packaging/Info.plist >"$app/Contents/Info.plist"

zip="$out/term-$version-macos.zip"
rm -f "$zip"
ditto -c -k --keepParent "$app" "$zip"

printf 'app: %s\n' "$app" >&2
printf 'zip: %s\n' "$zip" >&2
printf 'version: %s (%s), %s\n' "$version" "$plist_version" "$BUILD_DATE" >&2
