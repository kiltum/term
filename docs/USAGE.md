# term user guide

This is the detailed companion to the [README](../README.md): build and run
commands, session behavior, the text client, configuration and packaging.

## Requirements

- Go 1.27.3+ (the version declared in `go.mod`)
- `make`
- macOS 13+ (Apple silicon or Intel) with the Xcode command-line tools (cgo)
- Linux with a C toolchain and X11/Wayland/EGL development packages for the
  Gio UI; see [LINUX.md](LINUX.md). The core, workers, control plane, MCP server
  and text client build and run without a display.
- For the full `make` (format, lint, test, build): the pinned golangci-lint,
  gofumpt, goimports and benchstat, installed once with `make tools`.

## Build and run

```sh
make tools                    # once: pinned developer tools
make build                    # needs only Go and the C toolchain
./bin/term -version
./bin/term-headless -version  # pure-Go core/worker/proxy companion
make run                      # login shell
./bin/term -e 'vim'           # arbitrary command
./bin/term -font-size 16
./bin/term -theme 'Rose Pine Moon'   # this run only; see -list-themes
./bin/term -list-fonts -cyrillic     # monospaced fonts with Cyrillic glyphs
./bin/term -config ./config.example.toml
./bin/term icat picture.png          # inline image viewer
./bin/term help                      # commands, flags and examples
TERM_DEBUG=1 make run                # event-loop debug logging
```

Packaging and cross-build targets:

```sh
make linux                    # static Linux term-headless, amd64 + arm64
UI=0 make linux-packages      # .deb/.rpm for term-headless (from any machine)
make linux-packages           # on Linux: headless and UI packages
make dist                     # macOS zip + Linux packages for this version
make package                  # universal unsigned dist/term.app + zip
```

`make build` and `make run` need only Go and the C toolchain. Plain `make`
(which runs `fmt-check vet test build linux`), `make lint`, `make fmt` and
`make fmt-check` also use the pinned developer tools: `make tools` installs
them into `$(go env GOPATH)/bin`, where the Makefile looks. A missing tool
stops the target with a `run 'make tools' once` hint instead of a shell error.

## Sessions, windows and attach

Closing a window detaches it; the core and its panes keep running. This is the
local multiplexer path and needs no tmux or SSH. Additional windows (`Cmd+N`)
are created inside the same UI process, so macOS shows one application.
`term ls` shows which sessions are attached, and `term attach <id>` chooses one
explicitly. A session is a workspace, not a tab:
`cmd+t` adds a tab or split (one pane and worker) inside the current session,
while `cmd+n` creates a separate session/window.

Without an id, `term` and `term attach` join the newest session that has no
resize owner, or create a new session when every one is already attached.
`term attach <id>` can also join a session another window or agent drives:
input is shared, resize follows the smallest interactive client, and
`term attach --read-only <id>` stays an observer.

Running `term attach` (local or `--ssh`) inside a term pane reuses the window
showing that pane; `cmd+alt+w` returns to the previous session.
`term attach --destroy <id>` removes the session when that view closes or is
replaced. Set `[window] attach-in-place = false` to make attach open a new
window instead. `Cmd+N` always creates a fresh session rather than reattaching
to a detached one.

When several sessions are available and at least one is free, the launch
window shows a picker: arrows or `j`/`k` choose, Enter attaches, `r` renames,
`d` deletes the selected session after a `y`/`N` confirmation (this works even
for a session another window controls, so a wedged program can be removed
without entering it), `n` creates a session and `q` quits. When every session
is already attached, a plain `term` launch creates a new session instead;
`term attach` with no id still opens the picker, and `term attach <id>` joins
one explicitly.

`term ctl` is the headless control CLI (`ls`, `new`, `panes`, `send`, `keys`,
`capture`, `wait`, `resize`, `close`); a session it creates keeps running after
the command exits. `term cp` moves one file between this machine and a local or
remote session's working directory over the same SSH target as attach;
`term mcp` exposes upload/download as tools. A core update is handed over to
the new binary without ending sessions: clients reconnect and reattach, and a
running child keeps its original worker until the pane exits.

`term mcp` exposes the same control plane to local agents over stdio using the
Model Context Protocol. A session created through MCP is controlled by that
server; on a shared-session core an agent may attach to a UI-owned session with
input only (no resize), and an older core makes it read-only. The tools include
`term_screenshot`, which renders a pane's visible grid to PNG with the headless
software renderer, so an agent can look at the screen without a display server
or macOS screen-recording permission. `term mcp help` prints a task-oriented
guide written for an LLM/automation agent, including safety rules, the
recommended workflow and a per-tool reference.

## Text client and constrained hosts

`term tui` (also `term-headless tui`) renders a session with ANSI escapes in
the current terminal, using the same core, protocol and input encoding as the
GUI. The text path needs no GPU or display, and `term-headless tui` is pure Go,
which makes it the fallback for servers, serial and air-gapped hosts, and
low-memory machines. With several sessions it shows a picker (arrows or
`j`/`k`, Enter attaches, `n` creates, `q` quits). On a shared-session core, a
session already driven by another client accepts an input-only attachment (the
TUI can type without changing geometry); an older core falls back to read-only.
`Ctrl+Q` detaches without touching the session. Inline images, mouse selection
and scrollback browsing are not available.

`term install-cli` symlinks `term` and `term-headless` into `/usr/local/bin`
when it is writable, otherwise `~/.local/bin`; the app menu has the same action
under “Install Command Line Tool…”. It is never automatic and refuses to
replace files it did not create. `term uninstall-cli` removes only those links.
For `--ssh`, a bare remote `term-headless` is resolved through the remote
`PATH`, then `~/.local/bin`, `~/bin`, `/usr/local/bin`, `/opt/homebrew/bin`,
`/usr/bin` and `/bin`; pass `--remote-term /path/to/term-headless` for a custom
install.

On macOS the main binary checks for a Metal device at startup and, when there
is none (most GPU-less virtual machines), runs the `term-gl` OpenGL build that
ships next to it. `-opengl` forces that build; `TERM_GL_ACTIVE=1` is an
internal loop guard.

## Version and package

`term -version` prints the release tag (or `dev`), source commit, build time and
toolchain. `make build` stamps these automatically; packaging can override them
for a reproducible artifact:

```sh
make build VERSION=v1.0.0 COMMIT=$(git rev-parse --short HEAD) \
  BUILD_DATE=$(date -u +%Y-%m-%dT%H:%M:%SZ)
```

macOS packaging:

```sh
make package            # clean user build: dist/term.app + dist/term-<version>-macos.zip
make local              # diagnostic build installed at /Applications/term.app
make package DIAG=1     # diagnostic bundle (for a tester who must capture a hang)
make sign CODESIGN_IDENTITY='Developer ID Application: Your Name (TEAMID)'
make notarize NOTARY_PROFILE=term-notary
```

`make package` is the artifact for users. `make local` builds the diagnostic
variant in `dist-local/` (`term -version` ends with `diag`, and SIGUSR1 writes
goroutine stacks) and installs it, so it never overwrites the clean user
artifact; override the destination with `INSTALL_DIR=...`. Quit the running app
first. Neither target requires an Apple Developer key. `make sign` and
`make notarize` are separate opt-in steps and explain what to set when the
identity or keychain profile is missing. `CODESIGN_IDENTITY=-` performs an
ad-hoc signature for local testing.

The bundle includes `Contents/Resources/term-hang-report.sh`: a tester who sees
a hang runs it from another terminal and sends the one archive it prints. See
[DEBUGGING.md](DEBUGGING.md).

`make icons` regenerates the app-icon assets from the master artwork and needs
ImageMagick; see [icon/README.md](../icon/README.md).

Linux packaging and runtime dependencies are covered in [LINUX.md](LINUX.md).

## Session state

The last working directory is stored as machine-local state, separate from the
config:

```
$XDG_STATE_HOME/term/state.json      # when XDG_STATE_HOME is absolute
~/.local/state/term/state.json       # otherwise
```

The file is written atomically with private permissions and is safe to delete
to reset the saved directory. A new tab, split or window starts in the focused
pane's shell directory; the first window after launch uses the last saved
directory unless `[shell] working-directory` overrides it. Window placement is
left to the window manager and the initial size comes from `[window]`, matching
other terminal emulators; geometry is not persisted across launches.

## Configuration

On a first launch with no flags, `term` creates
`$XDG_CONFIG_HOME/term/config.toml` (when that variable is absolute) or
`~/.config/term/config.toml` with the commented defaults, so there is a
complete file to edit immediately. If you already have a config and want to
expand or regenerate it, the dumper is the same content:

```sh
# Write to a new file, then replace the config: a redirect onto the file
# term reads would truncate it before the load.
./bin/term -dump-config > ~/.config/term/config.toml.new
mv ~/.config/term/config.toml.new ~/.config/term/config.toml
```

The output names the config file it was generated from on its first line and
finishes that advice with the exact write-back command, so copying it is
enough. It prints every option with a comment. Values still at their default
are commented out, while the active lines reproduce the current settings, so
an existing config passed through `-dump-config` expands with the defaults you
have not changed. Edit only what you need; unknown keys and invalid values
fail startup with a clear message.
[config.example.toml](../config.example.toml) is a checked-in copy.

A configuration left by an earlier release at
`~/Library/Application Support/term/config.toml` is still read when the new
path does not exist, and it suppresses first-run creation; move it to the new
directory to make it the active file. Relative theme and font paths resolve
against the config file's directory.

Settings cover:

- **Fonts** — `font-family` (installed family), `font-file`/`font-index` for a
  `.ttf`/`.otf`/`.ttc`/`.otc`, `font-size`, `line-height`. `term -list-fonts`
  lists monospaced families; add `-cyrillic`, `-hebrew`, `-greek`, `-arabic`,
  `-devanagari` or `-thai` (or `-script name`, `-chars "..."`; add `-any` to
  match any requested script instead of all) to keep only
  families whose regular face covers the sample completely. For example,
  `Courier` has no Cyrillic and is omitted, while `Courier New` is listed.
  `-v` shows styles, path and coverage; `-json` is machine-readable.
  Monospaced fonts are recommended; empty keeps the embedded Go Mono.
- **Themes** — `[theme] name` selects an embedded theme from the bundled
  Ghostty catalogue, for example `"Rose Pine Moon"`, `"Kanagawa Wave"` or
  `"default"`; `./bin/term -list-themes` prints every name. `file = "..."` loads
  a kitty `.conf`, Ghostty `.toml`, YAML, iTerm2 `.itermcolors` or Apple
  Terminal `.terminal` theme instead. Inline color keys override the selected
  theme; `selection` sets the highlight accent. `term -theme <name-or-file>`
  uses a theme for that run only, without editing the config. Inside a window,
  `cmd+i` opens a live theme list: ↑/↓ (or j/k) previews on that window only,
  Enter keeps it and Esc restores the previous theme.
- **Window, tabs and shell** — `[window] title/width/height/quit-on-last-close`,
  `[tabbar] font-family/font-file/font-index/font-size/width/max-width/delimiter-size`,
  `[tabbar.colors] foreground/background/active-background/accent/delimiter`,
  `[shell] program/args/working-directory`, `[env]`,
  `[cursor] style/blink`, `[cursor.layout-colors]` (macOS: cursor color per
  keyboard layout), `[broadcast] color/width` (frame around a window while
  broadcast input is on; red and 2 dp by default, `width = 0` hides it).
- **Behavior** — `scrollback`, `scroll-multiplier`, `[selection]
  copy-on-select/clear-on-copy/word-chars`, `[clipboard] osc52`,
  `[notifications]`, `[bell] sound/visual`, `[paste] warn/max-bytes` and
  `[search] case`.
- **Font fallback** — `font-fallback = true` (default) and
  `fallback-fonts = ["Family", ...]` cover glyphs the primary font lacks.
- **Ligatures and OSC 50** — `font-ligatures = true` shapes printable ASCII
  runs so Fira Code/JetBrains Mono ligatures render. `font-osc50` controls
  application-driven OSC 50 font changes and defaults to `true`; set it to
  `false` to disable them.
- **Live reload** — `[reload] watch = true` (the default) applies a settled
  `config.toml` change without a keypress; `cmd+alt+r` or `SIGHUP` forces one.
  The reload reapplies theme, fonts, ligatures, tab-bar settings, keybindings
  and policy without restarting. An invalid or unreadable file leaves the
  running settings untouched and is not retried until the file changes again;
  set `watch = false` to disable automatic reloads.
- **Keybindings** — `[keybindings]` is written action first, for example
  `paste = "cmd+v"`, `new-tab = "cmd+t"`, `split-right = "cmd+d"`,
  `broadcast-input = "cmd+shift+i"` or
  `font-increase = ["cmd+equal", "cmd+shift+plus"]`; `"none"` unbinds an
  action. Unknown keys or actions fail startup. The live theme preview is the
  `theme-menu` action (default `cmd+i`).
- **Shell note (zsh)** — modified arrows arrive as xterm CSI sequences:
  `ESC[1;3D` / `ESC[1;3C` for Option+Left/Right and `ESC[1;5D` / `ESC[1;5C`
  for Ctrl+Left/Right. Bash/readline binds these by default; zsh does not, so
  zsh needs them in `~/.zshrc` (use `bindkey -M viins` in vi mode):

  ```zsh
  bindkey '^[[1;3D' backward-word
  bindkey '^[[1;3C' forward-word
  bindkey '^[[1;5D' backward-word
  bindkey '^[[1;5C' forward-word
  ```
- **Tabs and splits** — `cmd+t` opens a tab, `cmd+1` … `cmd+9` select a tab
  (`cmd+0` stays font reset), `cmd+shift+left/right` cycle tabs,
  `cmd+d` / `cmd+shift+d` split right/down, `cmd+shift+i` toggles broadcast
  input (typing and paste go to every pane and tab in this window; the title
  shows `[broadcast]` and the window gets a frame, red and 2 dp by default;
  mouse, focus reports and other windows are unaffected),
  `cmd+[` / `cmd+]` cycle panes,
  `cmd+w` closes the focused pane (and the window when it was the last),
  `cmd+alt+arrows` moves focus in a direction, `cmd+alt+r` reloads the config
  and `cmd+alt+w` closes the whole window. A new window, tab or split starts in
  the focused pane's shell directory (read from the child process, with OSC 7
  as fallback), not in the home directory. Drag a
  divider to resize splits; the tab strip scrolls with the wheel when there are
  more tabs than fit.

`-font-size`, `-theme` and `-config` override file values.

## Per-layout cursor colors (macOS)

`term` can color the cursor by the active keyboard layout, so a glance tells
you whether you are typing US, Russian–PC or anything else:

```toml
[cursor.layout-colors]
"com.apple.keylayout.US"         = "#00ff00"
"com.apple.keylayout.RussianWin" = "#ff0000"
```

Run `term input-source` to see the active id, or `term input-source --watch`
and switch layouts to collect each id. The color applies live and replaces the
theme/default cursor color; an application that sets its own cursor color
(OSC 12) still wins.

macOS shows its input-source switch bubble when you change layouts. There is
no official setting to hide it, but this undocumented preference removes it
for all applications (log out and back in afterwards):

```sh
defaults write kCFPreferencesAnyApplication TSMLanguageIndicatorEnabled -bool false
```

Undo with `defaults delete kCFPreferencesAnyApplication TSMLanguageIndicatorEnabled`.
The key is not supported by Apple and may change between macOS releases.

## Visual tour and images

Run `sh tests/feature-tour.sh` for a guided visual tour of colors, attributes,
cursor styles, Unicode widths, tabs/splits prompts, images/GIFs, sixel (when
installed), mouse/focus, OSC 22 and `term icat`; `sh tests/osc22-osc50.sh`
focuses on pointer shapes and OSC 50 font changes.

Display images inline with the built-in viewer:

```sh
term icat picture.png
term icat --cols 40 --rows 20 photo.jpg
term icat --unicode-placeholder picture.png
term icat animated.gif
```

`-cols`/`-rows` fit the image to the terminal grid; static PNG/JPEG/GIF use
kitty direct placements, `--unicode-placeholder` uses U+10EEEE cells, and
animated GIFs use kitty full-frame animation.

## See also

- [README](../README.md)
- [Comparison](COMPARISON.md)
- [Architecture](ARCHITECTURE.md)
- [Protocol support](PROTOCOL.md)
- [Security model](SECURITY.md)
- [Testing](TESTING.md)
- [Releasing](RELEASING.md)
- [Roadmap](ROADMAP.md)
- [Debugging a hang](DEBUGGING.md)
- [Linux notes](LINUX.md)
