# Releasing

Versioning is Semantic Versioning: tags are `vMAJOR.MINOR.PATCH`, and release
candidates append `-rc.N` (`v1.0.0-rc.1`). The Go module path stays
`github.com/kiltum/term` for the v1 line; a future v2 would require a `/v2`
module path.

`make build` stamps the build identity from the nearest tag, the commit and the
UTC build time. A plain `go build` or `go run` reports `dev`. `term -version`
prints the same identity, and binaries installed with
`go install github.com/kiltum/term/cmd/term@v1.2.3` pick the module version up
from build metadata.

## Checklist

1. Start from a clean tree on `main`; `git status` must be empty.
2. Run the gates:

   ```sh
   make fmt-check lint test test-race conformance
   make fuzz-short
   make vtdiff
   ```

3. Run `sh tests/feature-tour.sh` in a real window and the release items in
   `docs/SMOKE.md` (including `vttest`).
4. Re-record benchmarks if a hot path changed, and compare:

   ```sh
   make bench-record BENCH_FILE=/tmp/term-new.txt
   make bench-compare BENCH_NEW=/tmp/term-new.txt
   ```

   `bench-record` writes the file its `BENCH_FILE` names; the default is the
   checked-in baseline under `benchmarks/`. Commit a new baseline only when
   the change is deliberate.

5. Update `CHANGELOG.md` with the release date and notable changes, then commit.
6. Build the candidate explicitly and verify the identity:

   ```sh
   make build VERSION=v1.0.0-rc.1
   ./bin/term -version
   ```

   For a reproducible timestamp set `SOURCE_DATE_EPOCH` (seconds since epoch);
   `make build` converts it to UTC for the stamp.
7. Create an annotated tag on the reviewed commit and verify it drives the
   build:

   ```sh
   git tag -a v1.0.0-rc.1 -m 'term v1.0.0-rc.1'
   make build
   ./bin/term -version   # reports v1.0.0-rc.1
   ```

8. Push the commit and tag.

## Packaging (macOS)

```sh
make package                    # unsigned universal dist/term.app + zip
make local                      # diagnostic build installed at /Applications/term.app
make package DIAG=1             # diagnostic bundle for a tester
make sign CODESIGN_IDENTITY='Developer ID Application: Name (TEAMID)'
make notarize NOTARY_PROFILE=term-notary
```

`make package` builds `darwin/arm64` and `darwin/amd64` with cgo, combines them
with `lipo`, copies `icon/platform/terminal.icns` to `AppIcon.icns` and fills
`packaging/Info.plist` with the bundle id, numeric version and build number.
The result is `dist/term.app` and `dist/term-<version>-macos.zip`; no Apple key
is needed for this step. Builds set `MACOSX_DEPLOYMENT_TARGET` from `MACOS_MIN`
(13.0), so a bundle made on a newer macOS still starts on the advertised
minimum; check with
`otool -l dist/term.app/Contents/MacOS/term | grep -A3 LC_BUILD_VERSION`.

`make local` is the developer install path: it builds the diagnostic variant
(SIGUSR1 stack dumps; `term -version` ends with `diag`) into `dist-local/`,
then removes the previous `/Applications/term.app` and copies the new bundle
with `ditto`. `make package` stays the clean user artifact; use
`make package DIAG=1` when a tester needs the hang diagnostics. The bundle
ships `Contents/Resources/term-hang-report.sh`, which collects a hang into one
archive. Quit the running app first so the old process is not left running old
code. `INSTALL_DIR` overrides the destination.

`make sign` is opt-in and requires a Developer ID Application identity in the
keychain. It signs the bundled `term-gl` and `term-headless` helpers before
the bundle, because a universal Go binary carries an ad-hoc signature only in
its arm64 slice and an unsigned amd64 slice fails notarization.
`make notarize` additionally requires a notarytool keychain profile
created with:

```sh
xcrun notarytool store-credentials term-notary \
  --apple-id you@example.com --team-id TEAMID --password app-specific-password
```

Without those credentials the targets fail with a message naming the missing
variable; the unsigned `.app` remains usable for local testing. Use
`CODESIGN_IDENTITY=-` for an ad-hoc signature without a Developer ID.
`make notarize` staples the bundle and then rebuilds
`term-<version>-macos.zip`, so the distributed zip contains the ticket; the
`term-notarize.zip` upload is a by-product.

Overrides: `BUNDLE_ID` (default `dev.kiltum.term`), `BUILD_NUMBER` (default
`1`), `MACOS_MIN` (default `13.0`), `ARCHS` (default `arm64 amd64`) and
`OUT_DIR` (default `dist`).

## Packaging (Linux)

```sh
make tools                      # once; installs the pinned nfpm
UI=0 make linux-packages        # headless .deb/.rpm for amd64 and arm64
make linux-packages             # on a Linux host: also the Gio UI package
make deb                        # one format only; make rpm for the other
make dist                       # macOS zip + Linux packages for one version
```

Artifacts land in `dist/linux/`: `term-headless_<version>-1_<arch>.deb`,
`term-headless-<version>-1.<rpmarch>.rpm`, and the same for `term` when its
Linux binary exists and `UI=1`. Headless packages cross-build anywhere; the UI
package needs a Linux host with the X11/Wayland/EGL development packages and
`make linux-ui` (docs/LINUX.md). A pre-release or dirty version uses `~` in the
release segment (`1.0.0-~rc.4`) so Debian and RPM sort it below the final
(`1.0.0-1`). The packages carry the license files; the UI package adds a
desktop entry and hicolor icons. See docs/LINUX.md for install commands and
runtime dependencies. `make dist` clears previous zip/Linux artifacts first and
prints the final file list.

## Reproducibility

The Makefile passes `-trimpath` and pins the version, commit and build date.
Packagers should also set `SOURCE_DATE_EPOCH` and record the Go toolchain
version so a rebuild can be compared byte-for-byte where the platform toolchain
allows it.
