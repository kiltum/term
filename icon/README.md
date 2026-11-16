# Terminal app icon kit

This package contains the terminal icon concept as transparent PNG assets and
platform formats.

## macOS icon grid

macOS renders the whole 1024×1024 canvas in the Dock. Platform app icons keep
their artwork plate at 824×824, centered, leaving a 100 px transparent margin
on every side. `terminal-icon-1024.png` is the raw, edge-to-edge artwork;
everything the app actually uses is generated from it on that grid. Keeping the
margin is what makes the Dock icon the same visual size as other applications.

## Files
- `terminal-icon-1024.png` — raw master artwork (1024×1024, no Dock margin)
- `png/` — app-icon rasters on the macOS grid: 16, 32, 48, 64, 128, 256, 512 and 1024
- `platform/terminal.icns` — macOS icon (all standard representations)
- `platform/terminal.ico` — Windows icon (16–256 px)
- `platform/hicolor/` — Linux hicolor application icon directory structure
- `generate.sh` — regenerates every asset above from the master

## Regenerating

```sh
brew install imagemagick   # once
./icon/generate.sh
```

The script scales the artwork to 824/1024 of each target size and centers it on
a transparent canvas. It needs macOS `iconutil` for the `.icns`; without it the
PNG and `.ico` files are still updated. Review the resulting PNGs before
committing — binary assets cannot be reviewed in a text diff.

## Integration notes
- **macOS (running from source):** `icon/icon.go` embeds `png/terminal-512.png`
  and the app sets `NSApplication.applicationIconImage` on its first frame, so
  `make run` and `bin/term` show the icon without an app bundle.
- **macOS:** add `terminal.icns` to the app bundle as `AppIcon.icns` (or configure it in your build system).
- **Windows:** use `terminal.ico` as the executable/window icon.
- **Linux:** install `platform/hicolor/` contents into the icon theme hierarchy and reference the icon name `terminal`.
- **Cross-platform frameworks:** keep the 1024px PNG as the source asset; frameworks such as Tauri, Electron, Flutter, and Qt can consume platform-specific outputs or generate their own bundles.

The artwork is raster, not vector. Keep the 1024px master for future resizing or revisions.
