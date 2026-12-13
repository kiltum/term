# How term compares

This page backs the summary table in the [README](../README.md). It was
checked against each project's public documentation on **2026-12-13**. “No”
means no documented built-in feature, not that a plugin, external helper,
tmux, zellij or a script cannot add it.

Projects move fast. If a row is out of date, a correction with a source link
is welcome.

## Matrix

| | term | kitty | Ghostty | WezTerm | Rex |
|---|---|---|---|---|---|
| GPU rendering | Gio, Metal + OpenGL fallback | OpenGL | Metal / OpenGL | OpenGL | libghostty |
| Tabs and splits | Yes | Yes | Yes | Yes | Yes |
| Broadcast input | Yes, current window | Yes, broadcast kitten | No built-in; open PR | No built-in; plugins | No official; community module |
| Ligatures and font features | Yes | Yes | Yes | Yes | Via libghostty¹ |
| Kitty graphics | Yes, incl. animation and placeholders | Yes | Yes | Yes | Via libghostty¹ |
| iTerm2 inline images | Yes | No | No | Yes | No (libghostty) |
| Sixel | Yes | No | No | Experimental | No (libghostty) |
| Session survives closing the window | Yes | No built-in server | No built-in server | Remote mux only; local panes follow the GUI | Yes, server |
| Remote sessions | SSH stdio | SSH kittens + remote control; no persistent remote server | SSH setup/terminfo only | SSH and TLS domains | SSH and Tailscale |
| Remote side needs | static `term-headless` | local kitty + remote shell | local Ghostty + remote shell | compatible WezTerm | Rex server |
| Text/headless client | `term tui`; `term-headless tui` is pure Go | No | No | No | No |
| Session control API | `term ctl`, MCP, waits, capture, screenshot | Remote control protocol | AppleScript (input; no capture) | `wezterm cli` | CLI, server API, agent skill |
| Cursor color by keyboard layout | Yes (macOS) | No public option | No public option | No public option | No public option |
| In-window attach with return stack | Yes | No | No | No | No |
| Config | TOML, live reload | `kitty.conf`, reload key | Ghostty config, reload | Lua, auto reload | `init.lua` |
| Platforms | macOS GUI, Linux GUI/headless | macOS, Linux, BSD | macOS, Linux | macOS, Linux, Windows, BSD | macOS, iOS, Windows alpha; server on macOS/Linux/FreeBSD/Windows |

¹ Rex's public docs say the terminal is built on libghostty but do not itemize
its rendering features. The libghostty-based rows are therefore inherited
capabilities, not independently documented Rex options. Sixel and iTerm2
images are marked No because the Ghostty core does not implement them.

## What this means in practice

### Multiplexing, including locally

term’s multiplexer is the default, not a remote-only mode. The core owns
sessions locally too: close a window and attach it again, open several windows
on one session, attach `term tui` beside the GUI, or keep a long job alive
while the app is closed. No tmux, prefix key or extra server setup is needed
for local work.

kitty and Ghostty have no built-in session server, so local detach/attach is
usually delegated to tmux or zellij. WezTerm has mux domains and Rex a server,
but both are more visibly separate features rather than the default local
client path.

### Remote sessions

Three projects here have a real remote-session story without adding tmux:

- **term** runs a per-user core locally or on the remote host. The client
  connects over SSH stdio and sees the same sessions with the GUI, `term tui`,
  `term ls`, `term cp` or an MCP server. The remote side only needs the static
  `term-headless` binary, which ships as a Linux package.
- **WezTerm** defines multiplexing domains and can connect to a remote
  WezTerm multiplexer over SSH or TLS. The remote host needs a compatible
  WezTerm installed.
- **Rex** runs a server on Unix sockets, SSH or Tailscale. Sessions survive
  disconnects and server restarts; clients include the Mac app, iOS and a CLI.

**kitty** has SSH kittens, remote file handling and a remote-control protocol,
but its public documentation does not describe a persistent remote session
server. **Ghostty** documents SSH setup and terminfo installation, but no
built-in multiplexer; persistence is left to tmux, zellij or third-party tools
such as zmx.

### Clients

**term** is the only one of these with a built-in text client that renders a
session in an ANSI terminal. That matters on servers, serial consoles,
air-gapped hosts and low-memory machines where the GPU app cannot run. The same
session can be open in the GUI and the TUI at once; the TUI can attach
input-only when another client owns the geometry.

The others can approximate this with tmux or zellij, but that is a separate
multiplexer with its own state and keybindings.

term also has **in-window attach**: running `term attach` inside a pane
replaces that window's session, pushes the previous one onto a stack and
returns with `cmd+alt+w`. The other projects' public docs describe attaching
in new windows, tabs or their own client UI, not this replace-and-return
behavior.

### Broadcasting

Broadcasting is not unique to term; kitty has a built-in broadcast kitten that
types into all windows or a matched subset. term’s `cmd+shift+i` broadcasts to
every other pane in every tab of the current window, never across windows or
clients.

Ghostty has an open PR for broadcast groups but no released built-in action in
its public docs at this check. WezTerm has no built-in toggle and relies on
community plugins. Rex’s public docs do not list broadcast input; a community
module provides it.

### Rendering and images

All five support GPU rendering, tabs/splits and ligatures. Ghostty does support
ligatures (through font shaping and `font-feature`); it is not a differentiator.

Image support is where they separate:

- **term** implements the kitty graphics protocol (including animation and
  Unicode placeholders), iTerm2 inline images and sixel.
- **WezTerm** implements kitty graphics, iTerm2 images and experimental sixel.
- **kitty** and **Ghostty** implement the kitty graphics protocol. Their public
  docs do not list built-in sixel or iTerm2 image support. Ghostty's sixel
  discussion says it is not planned.
- **Rex** inherits kitty graphics and ligatures from libghostty.

### Automation

- **term** exposes `term ctl` and a stdio MCP server with create, send, wait,
  capture, screenshot, upload and download. It can read a pane's text or render
  its grid to PNG without screen-recording permission.
- **kitty** has a mature remote-control protocol (`kitten @`) over a socket or
  SSH.
- **WezTerm** has `wezterm cli` with `list`, `spawn`, `send-text` and related
  pane commands.
- **Rex** has a CLI, a server API, Lua scripting and an agent skill.
- **Ghostty** has AppleScript on macOS that can list terminals, send text and
  keys, split and close; its documented API does not expose screen contents.

### Config and platform comfort

`term` uses strict TOML, writes a commented default on first launch, can dump
the effective config and reloads live. kitty uses `kitty.conf`, Ghostty its own
config format, WezTerm Lua and Rex `init.lua`; all are perfectly good, they are
just different ergonomics.

The per-keyboard-layout cursor color is a `term` feature: a cursor color per
macOS input-source id, with the input-source id discoverable through
`term input-source --watch`. No public option for this was found in the other
projects' documentation; scripts could emulate it externally.

## Sources

- term: [architecture](ARCHITECTURE.md), [protocol support](PROTOCOL.md),
  [user guide](USAGE.md)
- Rex: [What's Rex](https://www.superlogical.com/rex/docs/what-is-rex),
  [server remote access](https://www.superlogical.com/rex/docs/linux/remote-access),
  [community broadcast module](https://github.com/jellynugget/rex-broadcast)
- kitty: [overview](https://sw.kovidgoyal.net/kitty/),
  [configuration](https://sw.kovidgoyal.net/kitty/conf/),
  [graphics protocol](https://sw.kovidgoyal.net/kitty/graphics-protocol/),
  [remote control](https://sw.kovidgoyal.net/kitty/rc_protocol/),
  [broadcast kitten](https://sw.kovidgoyal.net/kitty/kittens/broadcast/)
- Ghostty: [features](https://ghostty.org/docs/features),
  [config reference](https://ghostty.org/docs/config/reference),
  [SSH](https://ghostty.org/docs/features/ssh),
  [AppleScript](https://ghostty.org/docs/features/applescript),
  [sixel discussion](https://github.com/ghostty-org/ghostty/discussions/2496),
  [broadcast PR](https://github.com/ghostty-org/ghostty/pull/13745)
- WezTerm: [features](https://wezterm.org/features.html),
  [multiplexing](https://wezterm.org/multiplexing.html),
  [SSH domains](https://wezterm.org/config/lua/SshDomain.html),
  [CLI](https://wezterm.org/cli/cli/index.html),
  [broadcast issue](https://github.com/wezterm/wezterm/issues/4066)
