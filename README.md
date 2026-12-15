<p align="center">
  <img src="icon/png/terminal-128.png" width="96" alt="term icon">
</p>

<h1 align="center">term</h1>

<p align="center">
  <strong>A fast, session-first terminal and multiplexer that stays out of your way.</strong><br>
  GPU-rendered on macOS and Linux · sessions locally and over SSH · one core for the GUI, the TUI and agents
</p>

<p align="center">
  <a href="https://github.com/kiltum/term/releases/latest">Download</a>
  · <a href="docs/USAGE.md">User guide</a>
  · <a href="docs/COMPARISON.md">Comparison</a>
  · <a href="CHANGELOG.md">Changelog</a>
</p>

`term` is a terminal emulator and multiplexer written in Go. A small per-user
core owns your panes; the native GUI, an ANSI text client and automation tools
all attach to the same sessions. Close a window and the shell keeps running.
Attach again locally or over SSH, from a GUI or from a server with no display.

It is not a wrapper around another terminal. The VT core, renderer, input
encoder, session core and clients are all part of this repository.

## Why term?

- **A multiplexer by default.** Not an optional mode: the per-user core owns
  every pane. Close the window, run `term ls`, attach from the GUI or TUI, or
  open another window; tabs, splits, scrollback and programs stay. Several
  clients can share a session with input-only or read-only attachments.
- **Remote sessions without tmux.** `term attach --ssh host` attaches the local
  client to that host's core over SSH stdio. `term ls --ssh`, `term tui --ssh`
  and `term cp --ssh` use the same path. The remote side only needs the static
  `term-headless` binary.
- **A client for every situation.** The Gio GUI is the normal client. `term tui`
  renders the same session in any ANSI terminal; `term-headless tui` is pure Go
  and needs no GPU, display server or cgo. `term ctl` and `term mcp` let scripts
  and agents drive it headlessly.
- **Friendly to LLMs and scripts.** MCP is built in (`term mcp`), not a plugin.
  Agents can create or join sessions, send keys, wait for text, capture a pane,
  screenshot it and move files. term also implements the OSC 7501 program-status
  protocol introduced by Rex, so tools can report working, blocked or done in
  the tab bar, picker and `term ls`.
- **Details that make daily use calmer.** A VS Code-style find bar, per-pane
  font zoom, lossless resize reflow, selection auto-scroll, live config reload,
  configurable tab widths, background images, transparency and padding.
  Broadcast input is hard to miss: the window gets a red frame while it is on.
- **macOS polish that is hard to find elsewhere.** A cursor color can follow
  the active keyboard layout, so a glance shows whether you are typing US,
  Russian or anything else. Applications that set their own cursor color still
  win.
- **Careful defaults.** Terminal output is untrusted: clipboard writes ask by
  default, links are allowlisted and confirmed, image file transfers are
  refused, paste warns, and every sequence is capped. Local control is a
  same-user Unix socket, not a network listener; remote access is your own SSH.
- **Protocol depth.** Truecolor, 256/16 colors, wide chars and grapheme
  clusters, styled underlines, kitty keyboard, synchronized output, mouse and
  focus reporting, bracketed paste, hyperlinks, sixel, iTerm2 inline images and
  the kitty graphics protocol, including animation and Unicode placeholders.

## What's new in 1.1.13

`cmd+f` now opens an in-window find bar instead of a native text prompt:

- text field with a current/total match counter
- previous/next buttons, plus Up/Down, Enter/Shift+Enter and
  `cmd+g` / `cmd+shift+g`
- `Aa` case toggle, insensitive by default
- `Screen` / `History` scope; History searches all retained scrollback
- `×`, Esc or a click outside closes the bar and clears the highlight

Search now includes the visible screen when scrollback exists, and starts at
the match nearest the current viewport instead of jumping to the oldest one.

Recent releases also added broadcast input (`cmd+shift+i`), in-window
`term attach` with a return stack and `--destroy`, the agent-oriented
`term mcp help` guide, lossless resize reflow and selection auto-scroll. See
the [changelog](CHANGELOG.md).

## How it compares

The short version: **term, WezTerm and Rex have built-in remote multiplexing;
kitty and Ghostty leave persistence to tmux, zellij or an external helper.**
term is the one here with a built-in text-mode client, and it adds two details
the others do not document: per-keyboard-layout cursor colors and in-window
attach with a return stack.

| | term | kitty | Ghostty | WezTerm | Rex |
|---|---|---|---|---|---|
| GPU client | Yes | Yes | Yes | Yes | Yes (libghostty) |
| Tabs and splits | Yes | Yes | Yes | Yes | Yes |
| Broadcast input | Yes (one window) | Yes (broadcast kitten) | No (open PR) | No (plugins) | No (community module) |
| Ligatures | Yes | Yes | Yes | Yes | Yes (libghostty) |
| Inline images | kitty + iTerm2 + sixel | kitty | kitty | kitty + iTerm2 + sixel¹ | kitty (libghostty) |
| Built-in multiplexer / session core | Yes, local and remote | No built-in server | No built-in server | Mux domains | Server |
| Remote sessions over SSH | Yes | SSH kittens, no persistent server | SSH setup only | Yes (SSH/TLS domains) | Yes (SSH/Tailscale) |
| Text/headless client | Yes, `term tui` | No | No | No | No |
| Agent control | MCP, CLI, waits, screenshot | Remote control CLI | AppleScript (macOS; no capture) | CLI | CLI/API/agent skill |
| Cursor color by keyboard layout | Yes (macOS) | No public option | No public option | No public option | No public option |
| In-window attach with return stack | Yes | No | No | No | No |
| Config | TOML, live reload | `kitty.conf` | Ghostty config | Lua | `init.lua` |
| Platforms | macOS, Linux | macOS, Linux, BSD | macOS, Linux | macOS, Linux, Windows, BSD | macOS, iOS, Windows alpha; server on macOS/Linux/FreeBSD/Windows |

¹ WezTerm documents sixel as experimental. Rex's docs say it uses libghostty
but do not list every rendering feature; the libghostty rows reflect the
Ghostty core it inherits. Broadcasting is not a term-only feature: kitty ships
a broadcast kitten. Ghostty has an open PR for it, WezTerm relies on community
plugins, and Rex on a community module.

Checked against each project's public documentation on 2026-12-13. “No” means
no documented built-in feature, not that a plugin or external tool cannot add
it. The detailed matrix and source links are in
[docs/COMPARISON.md](docs/COMPARISON.md). Corrections with a source are welcome.

## Install

### macOS

Download the latest `term-v*-macos.zip` from
[Releases](https://github.com/kiltum/term/releases/latest), unzip it and move
`term.app` to Applications. The build is unsigned: on first launch,
right-click the app and choose **Open**.

### Linux

Release assets include static `term-headless` `.deb` and `.rpm` packages for
amd64 and arm64. The Gio UI is built from source on a Linux host; see
[docs/LINUX.md](docs/LINUX.md). The headless core, workers, control plane, MCP
server and text client need no X11 or Wayland.

### From source

```sh
git clone https://github.com/kiltum/term.git
cd term
make build          # Go 1.27.3+ and a C toolchain for the macOS GUI
./bin/term
```

`make build` produces `bin/term`, the OpenGL fallback `bin/term-gl` and the
pure-Go `bin/term-headless`. `make tools` installs the pinned developer tools
for linting, formatting and packaging. Full build, package and cross-build
instructions are in [docs/USAGE.md](docs/USAGE.md).

## Quick start

The most useful commands:

| Command | What it does |
|---|---|
| `term` | Open the picker, attach to a free session, or create one |
| `term ls` | List live sessions and whether they are attached |
| `term attach [id]` | Attach a GUI window to a session |
| `term tui [id]` | Attach in the current terminal, no GPU needed |
| `term attach --ssh me@dev [id]` | Attach to a session on another host |
| `term attach --destroy id` | Remove a session when its view closes |
| `term cp [--ssh host] SRC :DST` | Copy a file to or from a session's cwd |
| `term ctl <cmd>` | Script sessions: `ls`, `new`, `send`, `capture`, `wait` |
| `term mcp` | Start the stdio MCP server for local agents |
| `term help` | Commands, flags and examples |

Common keys:

| Key | Action |
|---|---|
| `cmd+t` | New tab |
| `cmd+n` | New window and session |
| `cmd+d` / `cmd+shift+d` | Split right / down |
| `cmd+[` / `cmd+]` | Previous / next pane |
| `cmd+1` … `cmd+9` | Select tab |
| `cmd+f` | Find bar |
| `cmd+i` | Live theme preview |
| `cmd+shift+i` | Broadcast input to every pane in the window (framed while on) |
| `cmd+alt+w` | Close the window (or return to the previous in-window attach) |
| `cmd+alt+r` | Reload configuration |

`cmd+alt+w` closes the window; `cmd+q` quits the whole application. Closing a
window detaches from its session, it does not kill it.

## Multiplexing, sessions and remote work

A session is a workspace, not a tab. `cmd+t` adds a tab or split inside the
current session; `cmd+n` creates a separate session and window. This is the
same multiplexer locally: `term ls`, `term attach` and `term tui` need no SSH
and no tmux. The GUI’s own windows are clients of the core, so closing one is a
detach, not an exit. Every session has an id you can list and attach to:

```sh
term ls
term attach 3
term attach --ssh me@dev 3      # the remote core keeps running
term tui 3                      # same session, text client
```

The remote host only needs `term-headless`. `make linux` cross-builds static
amd64 and arm64 binaries; the release packages install it under
`/usr/bin/term-headless`. A bare remote name is resolved through the remote
`PATH` and common install directories; `--remote-term /path` overrides it.

Running `term attach` inside a term pane reuses the window showing that pane,
keeps the previous session on a stack and returns with `cmd+alt+w`. Pass
`--destroy` to remove the targeted session when that view closes. Set
`[window] attach-in-place = false` to open a new window instead.

## Built for agents and LLMs

`term mcp` is a built-in MCP server, not an extension: it ships with the app and
talks to the local core over the same private socket as the GUI. `term ctl` is
the scriptable control CLI for everything else. A session created by either
keeps running after the command exits.

```sh
term ctl new --name build
term ctl send 2 1 'make test' --enter
term ctl wait 2 1 --match 'PASS' --timeout 120s
term ctl capture 2 1
```

The MCP tools list and create sessions, send input, capture output, wait for
text, screenshot a pane, upload and download. On a shared-session core, agents
can join a human session with input only, without taking over its geometry. A
pane screenshot is rendered by the software renderer, so it needs no macOS
screen-recording permission. `term mcp help` prints a task-oriented guide
written for an LLM.

For the programs themselves, term supports **OSC 7501**, the program-status
protocol introduced by Rex. A program can report `idle`, `working`, `done`,
`blocked` or `error`, with progress and a short message; term shows that state
in the tab bar, picker and `term ls` without turning it into bells or desktop
notifications. The canonical specification is
[docs/reference/osc-7501-program-status.md](docs/reference/osc-7501-program-status.md).

A minimal MCP client configuration:

```json
{
  "mcpServers": {
    "term": { "command": "term", "args": ["mcp"] }
  }
}
```

## Configuration

On first launch, `term` writes
`$XDG_CONFIG_HOME/term/config.toml`, or `~/.config/term/config.toml` when that
variable is not an absolute path. The file is strict TOML with commented
defaults. `term -dump-config` prints the effective config; `term -theme` and
`term -font-size` override values for one run.

```sh
term -dump-config > ~/.config/term/config.toml.new
mv ~/.config/term/config.toml.new ~/.config/term/config.toml
```

Themes, fonts, padding, opacity, background images, tab-bar style, keybindings
and policy reload live. `[reload] watch = true` is the default; `cmd+alt+r` and
SIGHUP force a reload.

```toml
[theme]
name = "Rose Pine Moon"

[cursor.layout-colors]
"com.apple.keylayout.US"         = "#00ff00"
"com.apple.keylayout.RussianWin" = "#ff0000"

[broadcast]
color = "#ff0000"   # frame while broadcast input is on
width = 2           # dp; 0 hides the frame
```

`term input-source --watch` prints the active macOS input-source id as you
switch layouts. Applications that set a cursor color with OSC 12 still win.

The full option list, keybinding syntax, font discovery
(`term -list-fonts -cyrillic`), theme formats and the text client are covered
in [docs/USAGE.md](docs/USAGE.md). A checked-in example is
[config.example.toml](config.example.toml).

## Security defaults

Terminal output is untrusted: a downloaded file, an SSH session or a CLI that
prints escape sequences can all try to change the terminal. The defaults are
deliberate.

- Local control uses a private Unix socket in a `0700` runtime directory, with
  `0600` permissions and a same-UID peer check. There is no network listener.
- Remote attach is plain SSH stdio with your own ssh configuration. term adds
  no listener and does not weaken `known_hosts`.
- OSC 52 clipboard writes ask by default; clipboard reads are denied. OSC 8
  links accept `http`, `https` and `mailto`, are sanitized, and open only after
  a confirmation showing the full URI.
- Inline images are budgeted. kitty file, temporary-file and shared-memory
  transfers are refused; sixel cannot reference files; oversized or malformed
  images are discarded before decoding. Paste warns on multiline or control
  text and is truncated only after confirmation.
- Session deletion, in-window attach and other control commands are client
  actions over same-user sockets. Terminal output cannot invoke them.
- Per-pane workers separate crashes and memory; they are not a security
  sandbox. A compromised worker still runs with your shell permissions.

The full policy, sequence caps and threat model are in
[docs/SECURITY.md](docs/SECURITY.md).

## Build and package

```sh
make test               # unit and golden tests
make test-race          # race detector
make lint fmt-check     # pinned tools; run `make tools` once
make package            # universal unsigned dist/term.app + zip
make dist               # macOS zip + Linux .deb/.rpm for this version
make linux              # static Linux term-headless for remote hosts
```

Release stamps come from `git describe --tags`; `term -version` prints the
version, commit, build time and toolchain. Packaging, signing, notarization and
Linux dependencies are documented in [docs/RELEASING.md](docs/RELEASING.md)
and [docs/LINUX.md](docs/LINUX.md).

## Documentation

- [User guide](docs/USAGE.md) — commands, sessions, config, themes, text client
- [Comparison](docs/COMPARISON.md) — feature matrix and public sources
- [Architecture](docs/ARCHITECTURE.md) — core, workers and clients
- [Protocol support](docs/PROTOCOL.md) — supported sequences
- [Security model](docs/SECURITY.md) — clipboard, hyperlinks, images, paste
- [Testing](docs/TESTING.md) — golden, fuzz and conformance workflow
- [Changelog](CHANGELOG.md)
- [Releasing](docs/RELEASING.md)
- [Roadmap](docs/ROADMAP.md)
- [Debugging a hang](docs/DEBUGGING.md)

## Contributing

Issues and merge requests are welcome, including LLM-assisted work. We review
the behavior and tests, not who typed the code. Include the commands you ran and
any manual checks; a focused MR and a reachable submitter are enough. See
[CONTRIBUTING.md](CONTRIBUTING.md) and the
[MR template](.github/pull_request_template.md).

## License

MIT — see [LICENSE](LICENSE).
