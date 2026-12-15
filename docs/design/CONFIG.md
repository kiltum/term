# Configuration and state ownership (M6)

Status: **implemented** (session reload, `GET_SESSION_CONFIG`; optional
`presentation-defaults` remains planned). This document assigns every current
option to the process that consumes it. It is the review checklist for the
config split and for remote clients.

The TOML schema remains shared and strict. Locally, core and client may read
the same `config.toml`; each consumes only its columns below. A remote core
reads its own server-side file; each client reads its own local file. **Client
config is never sent to the core**, and a worker never reads a config file: the
core passes the session/worker settings at spawn.

One schema, split by consumer and lifetime, is deliberate: two files would mean
two parsers that drift and two first-run/bootstrap stories. If a deployment
needs a minimal session-only file (a server, a container), the same schema can
be supplied with only session sections.

## Three categories

| Category | Examples | Owner | Lifetime |
|---|---|---|---|
| Session/worker config | shell, env, cwd, scrollback | core | session / core |
| Client config | fonts, theme base, opacity, padding, keybindings, policy | each UI client | client |
| Session state | app-set palette/default colors, DECSCUSR, modes, title, images, links | core/worker | session; streamed to clients |

Client config is **defaults and presentation**. Session state is **content and
application intent** and overrides client defaults when explicitly set.

## Option-by-option assignment

| Option / section | Owner | Notes |
|---|---|---|
| `font-family`, `font-file`, `font-index` | client | resolved locally per client |
| `font-family-bold`, `font-family-italic`, `font-family-bold-italic` | client | style faces are presentation |
| `font-fallback`, `fallback-fonts`, `emoji-font` | client | local font availability differs by machine |
| `font-ligatures`, `font-size`, `line-height` | client | client sends resulting grid/cell size |
| `font-osc50` | client | whether this client honors an application font request |
| `scrollback` | core/worker | retention belongs to the session |
| `scroll-multiplier` | client | viewport input |
| `[window] title` | client | fallback when no pane/app title exists |
| `[window] width`, `height` | client | initial client geometry |
| `[window] padding`, `opacity` | client | pure presentation |
| `[window] quit-on-last-close` | client policy | semantics change; see below |
| `[window] attach-in-place` | client policy | in-window vs new-window attach; see below |
| `[background]` | client | image path resolves on the client machine |
| `[tabbar]`, `[tabbar.colors]` | client | chrome |
| `[broadcast]` | client | broadcast-mode frame color and width |
| `[theme] name`, `file` and base colors | client | base palette/defaults |
| `[theme] selection` | client | selection/search accent |
| `[theme] palette` | client | base palette; app OSC 4 overrides are state |
| `[cursor] style`, `blink` | client | defaults; app DECSCUSR/mode 12 are state |
| `[shell]`, `[env]` | core | remote client cannot choose server shell/env |
| `[clipboard] osc52` | client | local clipboard and prompt |
| `[notifications]` | client | local desktop effects |
| `[bell]` | client | local sound/visual policy |
| `[paste] warn`, `max-bytes` | client | local clipboard read and confirmation |
| `[selection]` | client | selection behavior and copy policy |
| `[search] case` | client | search runs in the client over session rows |
| `[keybindings]` | client | actions are client-local |
| `[reload] watch` | per process | each process watches its own config file |
| last working directory (`state.json`) | core | runtime state, not config; seeds new sessions |

## Session state, not config

These are produced by the application or by the terminal's initial protocol
state and must be carried by the session:

| State | Encoding requirement |
|---|---|
| palette entries set by OSC 4 | per-entry `unset` or explicit RGB; OSC 104 returns to unset |
| default fg/bg/cursor set by OSC 10/11/12 | per-color `unset` or explicit RGB; OSC 110/111/112 return to unset |
| cursor style/blink set by DECSCUSR / mode 12 | explicit override vs client default |
| modes (application cursor, mouse, bracketed paste, kitty, focus, synchronized output) | full mode snapshot + change events |
| OSC 50 font request | session state; each client may honor it if `font-osc50` allows |
| title, cwd, shell integration, agent status | session state |
| links, images, inline graphics | session state with bounded replay for reattach |

The client renderer resolves:

```text
explicit session override (application set it)
    > client base color/style
```

The current `vt.Screen` stores concrete palette/cursor values but not the
"explicitly set" origin. M6 needs that distinction; otherwise a remote client's
theme cannot be honored for unset entries without losing application overrides.

## Presentation defaults for thin clients

A TUI, web client or a remote client with no local config still needs a usable
palette, cursor default and starting font size. The core may serve an optional
`presentation-defaults` feature: base palette, default fg/bg/cursor and a font
size hint, derived from the server-side theme sections. Rules:

- defaults are used **only for values the client did not set locally**;
- they are not session state and do not appear in pane snapshots;
- an application override (OSC 4/10/11/12, DECSCUSR) still beats both;
- two full clients with their own config are unaffected.

This gives "a remote only renders" without making one client's theme
authoritative. Fonts and emoji remain client-local: another machine cannot use
the server's font files.

## Color and cursor queries

`OSC 4;?`, `OSC 10;?`, `OSC 11;?`, `OSC 12;?` and DECRQSS cursor-style queries
are synchronous terminal replies, but clients may have different themes and
cursor defaults. Proposed policy:

1. Answer from application-set session overrides first.
2. For unset entries, use the **resize-capable client's** base colors, pushed on
   attach and theme reload. With several, the newest baseline wins; the session
   grid follows the smallest resize-capable client (ADR 0021).
3. With no resize-capable client attached, use the last pushed baseline or the
   canonical xterm baseline.
4. Clients with different themes still render their own base; only the reply
   baseline follows the resize-capable client.
5. DECRQSS cursor-style queries use an application set style first, then that
   client's default style/blink, then the canonical default.

This is the one intentional client-to-core presentation input. It is a query
baseline, not a UI config or a rendering instruction.

## Reload rules

- **Client config reload** applies fonts, theme base, opacity, padding,
  background, tab bar, keybindings, policy and search behavior to that client
  only. It never restarts a session.
- **Session config reload is owned by the core.** The core watches its own
  file, applies shell/env/cwd/TERM to new panes, and applies scrollback and
  other safe live settings to existing workers. The client never pushes session
  settings.
- The core exposes its resolved session config (`GET_SESSION_CONFIG`) so the
  launcher, `term ctl new`, MCP and remote attach do not re-implement
  resolution. A remote core answers with *its* settings; a client cannot
  choose the server's shell.
- A worker never watches a file.
- A failed parse leaves the previous config for that consumer.
- Locally one file can contain both; a font change should not force a core
  reload, and a shell change should not force a client font reload. Each
  consumer compares the fields it owns.

## Local vs remote

| Scenario | Session config | Client config |
|---|---|---|
| Local, one machine | `~/.config/term/config.toml` (session sections) | same file (client sections) |
| Client → remote core | remote server's config file, or an explicit `--session-config` bootstrap; exposed by `GET_SESSION_CONFIG` | client's local config file, or the core's optional presentation defaults |

A remote client may request "new pane/tab", but the remote core decides the
shell, environment, cwd rules and scrollback. A client cannot send font bytes,
opacity or policy to the core.

A client with no local config (minimal TUI, web, first run against a remote
core) may use the core's `presentation-defaults` for palette, cursor and font
size, as described above. Local values always win.

## Breaking semantics to design

- `quit-on-last-close` no longer maps cleanly: closing a window should detach.
  Replace it with explicit **detach** and **shutdown** actions/keybindings.
- `close-pane`/`close-tab` remain destructive and must be visually distinct
  from closing/detaching a window.
- `quit` must choose detach-client or shutdown-all-sessions; do not overload
  Cmd+Q silently.
- `attach-in-place` is client policy. When false, a `term attach` run inside a
  pane asks the window's control endpoint and, declined, falls back to the
  normal new-window launch. The target window's client config decides.
- Window geometry remains client/OS-owned and is not persisted; session/tab/
  split topology is core-owned.
- First-run config creation remains client-side for a local launch; a remote
  core needs its own server config bootstrap, which is out of scope for stage 1.

## Open decisions

- Whether `font-osc50` is purely client policy or also a session state request
  that survives reattach (proposed: request is state, honoring is client
  policy).
- Exact fields of `presentation-defaults`: palette, fg/bg/cursor and a font
  size hint are agreed; whether to include a base font family is not (a thin
  client may not have the server's fonts).
