# 0011. Live configuration reload

- Status: accepted
- Date: 2026-11-16

## Context

Changing a font, theme, keybinding or tab-bar color previously required closing
and reopening every window. The config file is already strictly validated at
startup, but a live window holds resolved font bytes, parsed keybindings,
screen-level theme state and per-pane renderers. Applying a partial reload
would leave mixed settings.

## Decision

- `cmd+alt+r` and SIGHUP request a reload. SIGHUP asks every live window through
  a process-wide registry; each window handles its own request on its Gio event
  loop. Bursts coalesce through a one-slot channel.
- `Options.Reload` returns a resolved `ReloadOptions` or an error. The callback
  runs `config.Load`, applies the authoritative `-font-size` override, resolves
  fonts/fallbacks/emoji/shell-independent settings and parses keybindings before
  returning. Read, validation or resolution failure logs a warning and changes
  nothing.
- `ReloadOptions.ApplyScreen` installs theme defaults/palette, scrollback and
  cursor style on each pane's `vt.Screen` under its session lock. Only after
  that succeeds does the window commit UI state, clear the tab-bar cache and
  mark each pane for renderer recreation. The existing frame path then
  recomputes cell metrics, PTY size and damage.
- A smaller scrollback cap can evict retained rows and shift absolute document
  coordinates, so selections and search highlights are cleared only in that
  case. Other reloads preserve them.
- Existing child processes are never restarted. The window keeps a reloaded
  config copy, so shell program/args, environment, theme, scrollback and cursor
  settings apply to tabs/splits opened after the reload. Initial window
  geometry, quit-on-last-close, the app icon and `-e` mode remain startup-only.

## Consequences

- Theme/font/keybinding/policy iteration is fast and safe; a bad file cannot
  wedge a working window.
- Reload work runs on the event loop; a slow font scan can pause one frame. It
  is user- or SIGHUP-triggered, not reachable from terminal output.
- OSC 50 per-pane font overrides are dropped on reload so the configured primary
  font takes effect.
- A successful reload publishes its resolved options as the template for
  subsequent windows, so `cmd+n` and Dock reopen pick up the new config too. A
  failed reload leaves the template unchanged.
