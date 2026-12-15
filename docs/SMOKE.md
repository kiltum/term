# Manual smoke checklist

Run these against `make run` (or `./bin/term`) on macOS before tagging a release.
Each item says what the user should see, so a failure is a concrete bug rather
than a vague "terminal feels wrong". Automated coverage exists for most of these
in `vt`, `internal/*` and esctest2; this file is the interactive layer.

> **M6 client notes.** Panes live in the core: closing a window detaches it and
> the children keep running. `Cmd+Q` closes every window in the process.
> Client presentation config reloads live; core-side session/worker settings
> (scrollback, shell/env for new panes) are not pushed yet.

## Full feature tour

- [ ] `sh tests/feature-tour.sh` walks colors, attributes, Unicode widths,
      cursor styles, tabs/splits prompts, selection/search, clipboard,
      notifications, hyperlinks, `term icat` images/GIFs, sixel (when
      installed), mouse/focus and OSC 22. `NO_PAUSE=1` runs it non-interactively;
      `TERM_BIN=./bin/term` selects the binary for `term icat`.
      It restores cursor/colors/modes on exit.

## Build and launch

- [ ] On a clean machine or with `XDG_CONFIG_HOME` pointed at an empty
      directory, run `./bin/term` with no flags: the first launch creates
      `$XDG_CONFIG_HOME/term/config.toml` (or `~/.config/term/config.toml`)
      with the commented defaults, mode `0600` in a `0700` directory, and the
      terminal still opens normally. Re-running keeps any edits; launching
      with `-config`, `-e` or `-font-size` does not create the file.
- [ ] `make fmt-check lint test` passes.
- [ ] `term --help` and `term help ls` list the subcommands, flags and
      examples; `term nope` prints the help and exits 2; `term ctl help` and
      `term mcp --help` describe their commands.
- [ ] `./bin/term -version` prints `term <version> (commit …, built …, go… os/arch)`;
      a tagged build shows the tag and an untagged build shows `dev`.
- [ ] `make run` opens a window with a working shell prompt and the prepared
      terminal icon in the Dock and the app switcher.
- [ ] `Cmd+Q` closes every window and the UI process exits; `cmd+alt+w` closes
      one window and only detaches it, while its shell and workers keep running.
      `term ls` shows the session as `free`, and `term attach <id>` opens it
      again.
- [ ] With `[window] quit-on-last-close = false`, run `term ls` and open a
      second window with `Cmd+N`: both windows belong to one UI process (one
      Dock/Cmd-Tab entry), not one application per window. Closing the last
      window leaves the process alive, and clicking its Dock icon reopens one.
      `Cmd+Q` still exits.
- [ ] In a term pane, `term attach <id>` switches that window to the session
      instead of opening a second taskbar entry; `cmd+alt+w` returns to the
      previous session, whose shell is still running.
- [ ] `term attach --destroy <id>` deletes that session when its view is
      closed or replaced; without `--destroy`, closing only detaches.
- [ ] With `[window] attach-in-place = false`, `term attach` run in a pane
      opens a separate window instead of replacing it.
- [ ] `-e 'printf "hello\n"; read x'` starts that command and exits on Enter.
- [ ] `term -e 'sleep 30'` then press `Cmd+W`: the window closes and the process
      exits 0 instead of reporting the child's kill status as a failure.
- [ ] `-font-size 20`, `-config <file>` and `TERM_DEBUG=1` behave.

## Remote over SSH

- [ ] Build `term-headless` (or copy the static Linux binary to a server with
      no Go/desktop libraries), then with sshd for the same user,
      `term attach --ssh localhost --remote-term "$PWD/bin/term-headless"`
      opens a window that renders a remote session; `term ls --ssh localhost
      --remote-term ...` lists it.
- [ ] Closing the remote window leaves the remote core/worker running and the
      session free; `term attach --ssh localhost ... <id>` reattaches it.
- [ ] With `term-headless` only in the remote `~/.local/bin` (not the
      non-interactive ssh PATH), a plain `term attach --ssh localhost` finds
      it; a custom `--remote-term PATH` still wins.
- [ ] A host requiring a password or an unknown host key fails with a clear
      ssh error instead of prompting on the GUI's non-TTY.
- [ ] Running `term attach --ssh ...` inside a term pane switches that window
      to the remote session; key-based auth is required because the GUI process
      may have no terminal for ssh prompts.
- [ ] `--ssh-env KEY=VALUE`, `--ssh-arg`, `--ssh-port` and `--remote-config`
      pass through as documented.

## Packaging

- [ ] `make package` creates `dist/term.app` and
      `dist/term-<version>-macos.zip` without an Apple Developer key.
- [ ] `make local` installs the diagnostic bundle at `/Applications/term.app`;
      its `-version` ends with `diag`, and
      `/Applications/term.app/Contents/Resources/term-hang-report.sh` is
      executable. After relaunching it, the standalone-launch checks below
      pass. `INSTALL_DIR=/tmp/term-apps make local` works without writing to
      `/Applications`.
- [ ] `dist/term.app/Contents/MacOS/term -version` (the user package) does not
      contain `diag`; `scripts/term-hang-report.sh` against a running release
      build collects system/sample data, says it is not a diagnostic build in
      `notes.txt`, and leaves the app running.
- [ ] `file dist/term.app/Contents/MacOS/term` reports a universal binary with
      `x86_64` and `arm64`; `plutil -lint dist/term.app/Contents/Info.plist`
      passes and the icon appears both in the Dock and the app switcher.
- [ ] `otool -l dist/term.app/Contents/MacOS/term | grep -A3 LC_BUILD_VERSION`
      prints `minos 13.0` (matching `LSMinimumSystemVersion`), not the build
      machine's version.
- [ ] `open dist/term.app` starts a working terminal; the bundle's `-version`
      reports the same version tag and commit as `./bin/term -version` (the
      build date differs between the two builds).
- [ ] Launching the bundle from Finder (not from a terminal) starts in the home
      directory, uses the account shell, prints no `setlocale` warnings and has
      a non-empty UTF-8 `LANG`; `[shell] working-directory` overrides the home
      default.
- [ ] `make sign` without `CODESIGN_IDENTITY` prints the missing-variable
      message and leaves the unsigned bundle intact; with
      `CODESIGN_IDENTITY=-` it ad-hoc signs and verifies.

## Core rendering and input

- [ ] Type ASCII, accented text, CJK, emoji (including a ZWJ family), and a
      combining mark; the cursor and column widths stay correct.
- [ ] `printf '\e[4:3mcurly\e[4:0m \e[4:2mdouble\e[0m\n'` shows distinct
      underline styles.
- [ ] `printf '\e[?5h'` flips to a light background with dark text;
      `printf '\e[?5l'` restores the theme.
- [ ] Scroll with the wheel, Shift+PageUp/PageDown, Shift+Home/End; typing,
      pasting or sending a key returns to the live screen. Program output and
      held-out wheel scrolling do not move it.
- [ ] Resize the window narrower and wider over a wrapped paragraph: the text
      rewraps instead of being truncated, and the cursor stays on its text.
- [ ] Print an unwrapped long line with `cat`, shrink the window below its
      width, then widen it again: the line wraps instead of being cut and comes
      back intact.
- [ ] Colored output (for example `ls --color=always -1`) narrowed enough to
      reflow does not gain a blank line between entries.
- [ ] While scrolled back, run a command that prints; the viewport stays
      anchored instead of jumping.

## Window polish

- [ ] `[window] padding = 12` leaves a uniform inset around the terminal grid;
      the tab bar and background stay full width and resizing keeps the inset.
      Padding 0 restores the edge-to-edge grid.
- [ ] `[window] opacity = 0.8` makes the window translucent; 1 restores it.
      The value applies on startup and after `cmd+alt+r` or a watched config
      save without restarting the shells.
- [ ] `[background] image = "wall.png"` shows the image behind the shell. With
      `fit = "cover"` it fills the content, `"contain"` letterboxes, `"stretch"`
      distorts to fill and `"tile"` repeats at natural size.
      `background.opacity = 0.5` blends it with the theme background.
- [ ] With a background image, default-background cells show the image while
      text stays readable; an explicit cell background (for example
      `printf '\e[41mred\e[0m'`) remains opaque. Selection and search
      highlights are visible over the image, and the cursor still shows.
- [ ] In a split, both panes share one background image, the pane gap keeps a
      visible divider, and padding shows the image rather than a flat border.
- [ ] Inline images (`term icat`, kitty, sixel) composite over the background.
- [ ] Saving a different background image or fit applies live; saving an
      unreadable/invalid image logs a warning and keeps the previous one.
- [ ] A missing background image at startup fails with a clear message; an
      invalid fit or an opacity outside its range also fails validation.

## Session state

- [ ] Move and resize a window, quit and relaunch: the new window opens at
      `[window] width`/`height` and the window manager chooses its position;
      the previous geometry is not restored.
- [ ] `cd` in one pane, then `Cmd+D` / `Cmd+Shift+D` or open a tab: the new
      pane starts in that directory. `Cmd+N` does the same for a new window.
- [ ] Quit and relaunch: the first window starts in the last saved directory.
      `[shell] working-directory` overrides both the saved and inherited
      directory.
- [ ] `$XDG_STATE_HOME/term/state.json` (or
      `~/.local/state/term/state.json`) contains only `last_directory`, is
      mode `0600`, and deleting it resets the behavior.

## Mouse, focus and paste

- [ ] Mouse reporting in `htop`/`vim` works (click, drag, wheel) after the
      application enables it.
- [ ] Shift+drag selects text even while mouse reporting is on.
- [ ] Click-drag selects; double-click selects a word; triple-click selects a
      line; dragging above/below the grid auto-scrolls and extends.
- [ ] `Cmd+C` copies the selection; paste it into TextEdit and compare.
- [ ] `Cmd+V` pastes; bracketed-paste applications (`read -e`, `vim`) receive
      `00~`/`01~` markers.
- [ ] Press `Cmd+V` twice while the first clipboard read or confirmation is
      still pending: the second paste is ignored rather than replacing the
      target or sending twice.
- [ ] A multiline paste or a paste containing ESC asks for confirmation; Cancel
      sends nothing and OK sends the original bytes. A clipboard larger than
      `[paste] max-bytes` also asks before sending the truncated prefix.
- [ ] A wide glyph (CJK or emoji) has a full-width cursor over both columns,
      not a half-width block. Placing the cursor on the continuation column
      still highlights the whole glyph.
- [ ] In fish, paste `tests/emoji.sh`'s sequence and move through it: mode
      2027 is on by default and stores flags/ZWJ families as one width-two
      cluster, with no neighbouring runes disappearing. Repeat with
      `printf '\e[?2027l'` to check xterm/wcwidth behavior (regional
      indicators one column each) for line editors that calculate their own
      grapheme widths.
- [ ] With `max-bytes` raised, paste a large payload into `cat > /tmp/paste-test`;
      the whole payload arrives and the UI stays responsive while it streams.
- [ ] Focus in/out is reported when the application enables DECSET 1004.
- [ ] With `[cursor] blink = false`, open two windows and a split: only the
      focused pane of the focused window shows the configured block/bar/
      underline cursor; every other pane and window shows a hollow cell
      outline, so focus is obvious without blinking. Compare with `blink = true`
      (the focused cursor blinks, the hollow ones never do).

## Clipboard, notifications and bell

- [ ] With `[clipboard] osc52 = "ask"` (default):
      `printf '\e]52;c;%s\a' "$(printf hello | base64)"` shows a confirmation.
      OK writes `hello`, Cancel writes nothing. Reads (`...;?`) never reply.
- [ ] `osc52 = "allow"` writes without a prompt; `"deny"` never writes and never
      prompts. A payload above 100 KiB is dropped.
- [ ] `printf '\e]9;hello\a'` shows a notification labeled `term`; sending a
      burst is rate-limited.
- [ ] `printf '\a'` beeps; a burst is rate-limited. Disable with
      `[bell] sound = false`.
- [ ] With `[bell] sound = false` and `visual = true`, `printf '\a'` flashes
      the window briefly and makes no sound; a burst is rate-limited. With both
      false, BEL is silent and shows nothing.
- [ ] Control characters and bidirectional overrides in titles/notifications are
      not displayed.
- [ ] `sh tests/hyperlink-demo.sh` underlines the OSC 8 links; Command-click
      (Ctrl-click where that is the shortcut) shows the full URI and opens only
      after confirmation. The bare URL and the `file:`/`javascript:` lines stay
      plain and are not clickable.

## Keyboard protocols

- [ ] `printf '\e[>1u'; cat -v` then Ctrl+A prints `^[[97;5u`; with kitty flag
      8 (`\e[>8u`), plain `a` prints `^[[97u` and Shift+A `^[[97;2u`.
- [ ] Ctrl+Shift+A with modifyOtherKeys level 1
      (`printf '\e[>4;1m'; cat -v`) prints `^[[27;6;65~`.
- [ ] Switch the macOS input source to Russian (or another non-Latin layout)
      and press Ctrl+D, Ctrl+[ and Ctrl+Shift+letter: the application receives
      the same control bytes as on the English layout, with no beep. Switch
      back and confirm nothing regressed.
- [ ] A kitty-aware TUI sees Enter, arrows and releases as expected (flag 2).
- [ ] Option/IME-composed text still inserts the composed character; no
      duplicate characters appear under kitty flag 8.
- [ ] `vim`, `htop`, `less`, `fzf`, `tmux` and the shell all behave normally.
- [ ] `mc` receives Ctrl+O/I/D (panel toggle, tab, delete) without the macOS
      system alert sound; the terminal's own BEL still sounds.

## Pointer shape and OSC 50 font

- [ ] `sh tests/osc22-osc50.sh` walks the common pointer shapes and font
      families with a pause after each sequence; `NO_PAUSE=1` runs it without
      prompts and `TERM_CONFIG=path` checks the same config the window uses.
      It restores the default pointer and font on exit.
- [ ] `printf '\e]22;pointer\a'` changes the pointer over the terminal pane to
      a hand; `printf '\e]22;default\a'` restores it. Unknown shapes fall back
      to the default. In a split, only the pane that received the sequence
      changes; the other panes and chrome keep their own cursor.
- [ ] `printf '\e]50;Menlo\a'` changes only that pane's font and the shell
      sees the new cell dimensions; `printf '\e]50;\a'` restores the default.
      Set `font-osc50 = false` to make OSC 50 ignored.

## Session identification

- [ ] With two or more live sessions running different things (`vim`, `make`,
      a plain shell), `term ls` shows a NAME, the active pane's TITLE and CWD,
      and `term ls --json` includes the same fields.
- [ ] Launching `term` with those sessions shows the picker with title and
      directory on each row; moving the selection renders a small preview of
      that session's visible screen in the client's font and theme.
- [ ] `term rename 2 build` changes the name in `term ls`, `term ctl ls`, the
      MCP listing and the picker; the pane, its shell and its scrollback are
      untouched. Press `r` in the picker to rename from the UI; an attached
      session must be renamed by its own window (the CLI briefly takes the
      controller slot only when the session is free).
- [ ] A session that sets no title or OSC 7 (plain `sh` without integration)
      still lists by id and renamed name, and its preview shows the actual
      screen rather than an empty box.

## Program status (OSC 7501)

- [ ] In a shell, send
      `printf '\e]7501;state=working:app=make:msg=QnVpbGRpbmc=\e\\'` and run
      `term ls`: the session shows `working` (the message decodes to
      "Building"). With two tabs, the unfocused tab shows a `*` marker and the
      window title is prefixed.
- [ ] `printf '\e]7501;state=blocked:kind=permission:msg=QXBwcm92ZT8=\e\\'`
      shows `blocked · permission` in the picker and `term ls`; the picker
      preview shows "Approve?".
- [ ] A child record (`id=build/test`) appears in the aggregate; `state=clear`
      without an id removes every record.
- [ ] The record disappears at the next shell prompt if it was `working` or
      `blocked`; a `done` record survives the prompt and process exit.
- [ ] A malformed report (bad base64, control character in `msg`, unknown
      state, oversized text) is ignored without affecting the shell, and a
      burst of reports cannot make memory grow without bound.
- [ ] `sh tests/osc7501.sh` (the Rex example script) shows `working` then
      `done` in the title/tab marker; `term ls` shows the same state. The
      OSC 7501 golden fixture is `vt/testdata/golden/conformance/program-status.golden`.

## Search and keybindings

- [ ] `Cmd+F` opens the find bar at the top right; typing searches the active
      pane, the counter shows the current/total matches and the first match is
      highlighted, with all matches highlighted.
- [ ] The bar's `↑`/`↓` buttons, `Up`/`Down`, `Enter`/`Shift+Enter` and
      `Cmd+G`/`Cmd+Shift+G` move between matches; the counter updates.
- [ ] `Aa` toggles case sensitivity; it starts insensitive by default.
      `Screen`/`History` limits the search to the live screen or includes
      all retained scrollback.
- [ ] `Escape` or the `×` button closes the bar and clears the highlight;
      typing does not reach the shell while the bar is open.
- [ ] Search works across a soft-wrapped line and with CJK/emoji.
- [ ] `[search] case = "sensitive"` starts the bar with case matching on;
      `"insensitive"` (default) matches either. The legacy `"smart"` starts
      insensitive.
- [ ] `[keybindings]` can rebind search, for example
      `search = "ctrl+shift+k"`; the old key stops working and the new one
      opens the find bar.
- [ ] `copy = "none"` unbinds the action without failing startup; an unknown
      key or action fails startup with a clear message.
- [ ] With two or more live sessions that include a free one, running `term`
      shows the session picker: Up/Down choose, Enter attaches, Esc closes the
      picker, attached rows are marked and `+ New session` starts one.
- [ ] When every live session is attached, running `term` creates a new
      session, while `term attach` with no id still opens the picker.
- [ ] `cmd+t` opens a second tab with its own shell and the tab bar appears;
      `cmd+shift+left/right` cycles tabs; `cmd+w` on the last pane of the last
      tab closes the window.
- [ ] `cmd+d` splits right and `cmd+shift+d` splits down; the divider is
      visible, each pane keeps its own prompt, output, selection and search,
      and the cursor appears only in the focused pane. Clicking a pane focuses
      it (and reports focus events when the child enabled DECSET 1004).
- [ ] Open two tabs or panes, press `cmd+shift+i`, and type in the focused pane:
      the same input appears in every pane of that window, the title shows
      `[broadcast]` and a red frame appears around the window. `cmd+shift+i`
      again stops duplication and removes the frame. Another window is
      unaffected; switching windows makes the framed one obvious.
- [ ] `[broadcast]` `color` changes the frame color and `width` its thickness
      in dp; `width = 0` hides the frame but keeps the `[broadcast]` title.
- [ ] `cmd+[` / `cmd+]` cycle panes; `cmd+alt+left/right/up/down` moves focus
      to the pane in that direction; `cmd+w` closes the focused pane and
      promotes its sibling; closing the last pane closes the tab.
- [ ] Dragging a split divider resizes both sides smoothly, keeps each pane at
      least a few pixels wide/tall, and survives a window resize. Clicking a
      divider does not start a selection or reach mouse reporting.
- [ ] With many tabs, the tab strip scrolls with the wheel or trackpad; the
      active tab is revealed on creation and switching, and clicks still select
      the visible tab.
- [ ] A background tab keeps rendering and resizing while hidden; switching
      back shows its current content rather than a stale frame. Its shell can
      also be made to exit while it is in the background: the tab is reaped and
      focus stays on the active tab.
- [ ] Type a burst of input and immediately press `Cmd+W` on the last pane: the
      window closes cleanly; queued key and edit events must not panic on the
      now-empty pane.
- [ ] `new-window = "cmd+n"` opens a second terminal window with its own shell;
      `close-window` closes only the focused window and `quit = "cmd+q"` closes
      all of them.
- [ ] `Cmd+=` / `Cmd+-` change the focused pane's font size and `Cmd+0` resets
      it; the pane's grid and PTY size follow while a neighbouring split keeps
      its own size. A new tab or split inherits the focused pane's zoom.

## Inline images

- [ ] `term icat tests/rose_small.jpg`, `term icat tests/rose.jpg` (large,
      fitted) and `term icat tests/horse.gif` (animated, full frames) display
      correctly and leave the prompt below; the image scrolls with its text and
      can be reached from the scrollback. Images placed before a client
      attaches are not replayed yet.
- [ ] `term icat --unicode-placeholder tests/rose_small.jpg` draws the image
      through U+10EEEE cells; selecting or scrolling the placeholder rows moves
      or copies the cells without exposing the placeholder character.
- [ ] `kitten icat icon/terminal-icon-1024.png` displays the standard icon
      render; the shell remains usable afterwards.
- [ ] `kitten icat tests/horse.gif` animates: kitty's icat names images by
      number (the `I` key), which must resolve to the newest image created with
      that number. No `_Gi=...;OK` reply text is left at the shell prompt
      (successful animation control is silent, as in kitty).
- [ ] `kitten icat --transfer-mode=stream icon/terminal-icon-1024.png` works
      without local file/shared-memory access.
- [ ] Resizing the window keeps the image visible and anchored to its text;
      text above and below rewraps around it without being covered. Entering or
      leaving `vim`, or resetting the terminal, clears it without stale pixels.
- [ ] A malformed or oversized image sequence does not hang or crash the
      terminal and does not corrupt surrounding text.
- [ ] A PNG with transparency (`term icat <file>.png`) keeps a stable blend
      while the cursor blinks over it: the translucent area does not darken on
      each repaint, and damaging an unrelated row does not re-blend it.
- [ ] A `U=1` placement that requests an absurd cell span (for example
      1000x500 cells for a 1x1 source) renders clamped to the pixel caps; the
      terminal stays responsive and its memory does not balloon.
- [ ] `img2sixel icon/terminal-icon-1024.png` (or another sixel emitter)
      displays the image, scrolls with its text and leaves the prompt below it;
      a transparent sixel image composites over the cell background.

## Window operations and reflow

- [ ] `printf '\e[?40h\e[?3h'` resizes to 132 columns and the OS window follows;
      `\e[?3l` returns to 80. (Without `?40h`, DECCOLM is ignored, as in xterm.)
- [ ] `CSI 8;rows;cols t`, maximize (9) and fullscreen (10) resize the grid, and
      the PTY child receives SIGWINCH.
- [ ] Hide/show with terminal tabs or the dock; the grid repaints fully.

## vttest

- [ ] Run `vttest`; menu 2 (screen features) passes, including the light/dark
      background (DECSCNM), tabs, margins and origin-mode pages.
- [ ] Menu 1 cursor movement, menu 6 reports and menu 8 VT102 features show no
      layout errors. Record any remaining failure as an issue with the exact
      menu/page.

## Config reload

Presentation settings apply live to every window. Session/worker settings
still need a core push path, so scrollback and shell/env changes only affect
new processes after a restart.

- [ ] Edit the config file and press `cmd+alt+r` (or send `SIGHUP`): theme,
      font, ligatures, padding, opacity, background, tab-bar colors/font,
      keybindings and policy settings update without closing the shells. New
      tabs/splits use the reloaded theme and cursor settings.
- [ ] With `[reload] watch = true` (default), save a theme/font/selection
      change and do nothing: the window applies it after the save settles. Set
      `watch = false`, save again, and confirm nothing changes until a manual
      reload.
- [ ] While watching, save an invalid value: the warning is logged, the old
      settings stay live, and the next valid save applies without restarting.
- [ ] A config file with an invalid value leaves the running window unchanged
      and logs a warning; the previous keybindings still work.
- [ ] Set an unknown `[theme] name`, missing theme file or invalid theme color
      and reload: the warning is logged, the window and its shells stay alive,
      and the previous theme remains applied.
- [ ] `-font-size` remains authoritative across a reload; a smaller
      `scrollback` clears selections/search in that window.

## Config, fonts and themes

- [ ] `term -dump-config > /tmp/config.toml` writes a commented file with
      unchanged defaults commented out; running `term -config
      /tmp/config.toml` works and the generated file is valid TOML. Its first
      line names the config file used, and the header shows the safe
      write-back command (`... > <path>.new && mv <path>.new <path>`).
- [ ] Re-dumping a config that sets only a few values keeps those lines active,
      comments the rest, and preserves behavior.
- [ ] `font-family = "Menlo"` (or another installed family) changes the font;
      an unknown family fails with a clear message.
- [ ] With `font-family = "Fira Code"` (or another limited font), paste
      `ƙʝƙʝ𝗁ƙʝƙ` and CJK text: the glyphs render through the fallback chain
      instead of tofu. `font-fallback = false` restores tofu for missing glyphs;
      `fallback-fonts = ["Menlo"]` is tried first; an unknown fallback family
      fails startup.
- [ ] With `font-family = "Fira Code"`, add
      `fallback-fonts = ["FiraCode Nerd Font Mono"]`: private-use Nerd icons
      (for example `printf ' \n'`) render instead of tofu. Nerd
      Fonts do not contain emoji themselves; color emoji come from the separate
      emoji rasterizer.
- [ ] With `font-family = "Fira Code"` and `font-ligatures = true`, print
      `-> => != === www`; the ligatures render as composed shapes, the cell
      grid and cursor stay aligned, and `www`/`===` do not shift following
      text. With `font-ligatures = false` they render as separate glyphs.
- [ ] With Fira Code ligatures on, `ls -l` a directory whose longest name ends
      in a stem (`banner-styled.golden`, an archive ending in `.zip`): the
      final character is complete, not clipped at the run boundary.
- [ ] With `font-family = "Menlo"` (or Fira Code), print
      `printf '\e[1mBold\e[0m \e[3mItalic\e[0m \e[1;3mBold Italic\e[0m\n'`:
      each run uses the family's real face. `font-family-bold`,
      `font-family-italic` and `font-family-bold-italic` select a different
      family per style; an explicit style family with no matching face fails
      startup with a clear message, while a missing face in the primary family
      falls back to synthesized bold or upright text.
- [ ] With `font-family = "Fira Code"` and `font-ligatures = true`, regular
      `-> => != ===` ligatures render; the same cells in bold or italic use the
      styled face without ligature shaping, and the cursor/grid stay aligned.
      Missing glyphs in a styled run still resolve through the fallback chain.
- [ ] Paste `😀 🚀 ❤️ 🇺🇦 👨‍👩‍👧‍👦` with `font-family = "Fira Code"`:
      the emoji render in color, upright and in two cells; the window stays
      responsive while they rasterise. `emoji-font = "Noto Color Emoji"`
      switches the artwork (the first Noto paint can take about a second);
      empty uses the fast system Apple emoji font. VS15 text presentation and
      plain `❤` stay monochrome.
- [ ] `font-file = "/path/to/font.ttf"` and `font-index` load a file/collection;
      `line-height = 1.2` changes cell height without clipping.
- [ ] `font-size` and `-font-size` (CLI override) apply; window size follows.
- [ ] `term -list-themes` prints the embedded catalogue (800+ names).
- [ ] `[theme] name = "Rose Pine Moon"` (or another embedded name, in any
      case) applies its palette; inline color keys override the named theme.
- [ ] `[theme] file = "/path/to/theme"` works for kitty `.conf`, Ghostty
      `.toml`, YAML, iTerm2 `.itermcolors` and Apple `.terminal` files.
- [ ] `theme.selection = "#ff8800"` changes the selection/search highlight;
      it stays readable on light and dark themes.
- [ ] `[window] title/width/height`, `[shell] program/args/working-directory`
      and `[env]` entries take effect; `-e` overrides the shell section.
- [ ] `[tabbar] font-family = "Menlo"` (or another installed family) changes
      only the tab labels, not terminal text; `font-size` changes their size
      and `font-file`/`font-index` load a file/collection. Empty family/file
      follows the terminal font.
- [ ] `[tabbar] delimiter-size` and `[tabbar.colors] delimiter` change the
      vertical borders between tabs; every tab has a left and right edge.
- [ ] `[tabbar.colors] foreground/background/active-background/accent` change
      only the tab strip; empty values follow the theme and selection accent.
      An invalid tab bar color, font size or font index fails startup.
- [ ] `[cursor] style/blink`, `scroll-multiplier`, `[selection]
      copy-on-select` and `clear-on-copy` behave.
- [ ] Unknown TOML keys, invalid colors, an unknown theme name and a missing
      theme file fail startup with clear messages.
