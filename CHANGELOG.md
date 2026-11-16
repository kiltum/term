# Changelog

All notable changes are recorded here. The project follows
[Semantic Versioning](https://semver.org/): `MAJOR.MINOR.PATCH`, with release
candidates tagged `-rc.N`.

## [Unreleased]

### Changed

- Window geometry is no longer saved or restored. New windows use
  `[window] width`/`height` and the window manager chooses their position,
  matching other terminal emulators. The last working directory is still
  persisted and still seeds new sessions.
- A pane without keyboard focus — an inactive split or any pane of an
  unfocused window — now draws a hollow cursor around the cell. The configured
  block/bar/underline style belongs to the focused pane of the focused window,
  so focus is visible even when `[cursor] blink = false`.

### Fixed

- The Dock and app-switcher icon now uses the macOS icon grid (824×824 artwork
  centered on a 1024×1024 canvas), so it renders at the same visual size as
  other applications. `make icons` regenerates the PNG, `.icns`, `.ico` and
  hicolor assets from the master artwork.

## [1.0.0-rc.4] - 2026-11-16

### Added

- Session state in `$XDG_STATE_HOME/term/state.json` (or
  `~/.local/state/term/state.json`): the last macOS window frame is restored
  on launch, clamped to a visible screen, and the last working directory seeds
  the first window.
- New tabs, splits and windows inherit the focused pane's shell working
  directory, read from `proc_pidinfo` on macOS and `/proc/<pid>/cwd` on Linux,
  with OSC 7 as a fallback. `[shell] working-directory` remains the explicit
  override.

## [1.0.0-rc.3] - 2026-11-16

### Changed

- The default configuration moved to `$XDG_CONFIG_HOME/term/config.toml`
  (or `~/.config/term/config.toml`), matching Ghostty, kitty and other CLI
  tools. The pre-XDG `Application Support` file is read only when the new
  default does not exist, so existing settings keep working.

## [1.0.0-rc.2] - 2026-11-16

### Added

- `make local` packages the app and installs it at `/Applications/term.app` for
  a one-command local upgrade.

### Fixed

- A Finder/Dock launch now starts sessions in the user's home directory instead
  of `/`, and uses the account shell from the directory service when `SHELL`
  is absent.
- Empty `LANG`/`LC_*` variables inherited from LaunchServices are dropped and a
  UTF-8 locale is derived from the macOS user locale, eliminating bash
  `setlocale` warnings at startup.
- `TERM_PROGRAM_VERSION` now comes from the build identity instead of the
  hard-coded `0.1.0`.

## [1.0.0-rc.1] - 2026-11-16

First release candidate.

### Added

- Pure, headless `vt` core: DEC ANSI parser, screen model, scrollback,
  damage tracking, reflow, grapheme clustering (mode 2027, on by default),
  truecolor/256/16 colors, styled underlines and the full SGR table.
- Terminal responses and reports: DA1/2/3, DSR, DECRQM, DECRQSS, XTGETTCAP,
  XTVERSION, rectangle checksums and XTWINOPS against a virtual window.
- OSC support: titles, palette and special colors, cwd, hyperlinks, clipboard,
  notifications, shell integration and font changes, with the security policy
  in `docs/SECURITY.md`.
- Inline graphics: iTerm2 OSC 1337, kitty direct-stream images with animation
  and Unicode placeholders, and sixel.
- macOS Gio application: tabs and splits with draggable ratios, directional
  focus, selection/copy, scrollback search, bracketed paste, mouse/focus
  reporting, IME commit text and live config reload.
- Fonts: embedded Go Mono, installed family/file loading, fallback chain,
  color emoji on macOS, programming ligatures, tab-bar font and colors.
- Configuration and themes: strict TOML defaults/validation/dump, embedded
  Ghostty/kitty theme catalogue and imported theme files.
- `term icat` image viewer with GIF animation and Unicode placeholders.
- Guided feature tour and focused OSC 22/50 walkthrough under `tests/`.
- Machine-checked protocol contract, golden screens, conformance fixtures,
  esctest2 and tuitest differential lanes, fuzzing and recorded benchmarks.

### Known limitations

- Copy mode, layout profiles and named keybinding profiles are not implemented.
- Linux packaging and color emoji rasterization are future work.
- Kitty partial-frame composition (`a=c`) is rejected; full-canvas animation
  frames are supported.
- `term icat --unicode-placeholder` shows the first animation frame only.
