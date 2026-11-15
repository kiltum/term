# Terminal app icon kit

This package contains the terminal icon concept as transparent PNG assets and platform formats.

## Files
- `terminal-icon-1024.png` — master PNG (1024×1024, transparent outside the rounded monitor frame)
- `png/` — common raster sizes: 16, 32, 48, 64, 128, 256, 512, 1024
- `platform/terminal.icns` — macOS icon
- `platform/terminal.ico` — Windows icon
- `platform/hicolor/` — Linux hicolor application icon directory structure

## Integration notes
- **macOS (running from source):** `icon/icon.go` embeds `png/terminal-512.png`
  and the app sets `NSApplication.applicationIconImage` on its first frame, so
  `make run` and `bin/term` show the icon without an app bundle.
- **macOS:** add `terminal.icns` to the app bundle as `AppIcon.icns` (or configure it in your build system).
- **Windows:** use `terminal.ico` as the executable/window icon.
- **Linux:** install `platform/hicolor/` contents into the icon theme hierarchy and reference the icon name `terminal`.
- **Cross-platform frameworks:** keep the 1024px PNG as the source asset; frameworks such as Tauri, Electron, Flutter, and Qt can consume platform-specific outputs or generate their own bundles.

The artwork is raster, not vector. Keep the 1024px master for future resizing or revisions.
