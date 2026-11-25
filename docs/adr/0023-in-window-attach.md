# 0023. In-window attach

- Status: accepted
- Date: 2026-11-25
- Supersedes: —

## Context

`term attach` and `term attach --ssh host` launch a second UI process, so a
user who runs the command in a pane gets a new window and a second taskbar
entry while the source pane keeps showing the shell that ran the command.

The client model is one window per core session: tabs and splits are a
session's topology, not a client-side collection of sessions. Showing another
session in the same window therefore means replacing the window's attachment,
not adding a tab. A process running in the pane cannot reach the GUI process
directly: workers are children of the core, and the GUI is a separate process.

## Decision

Add a small same-user Unix-socket control endpoint to each GUI process.

- The core exports `TERM_SESSION_ID`, `TERM_PANE_ID` and `TERM_CORE_SOCKET`
  into every pane's environment. They identify the core, session and pane
  whose PTY is running the command.
- Each GUI process listens on a private `c<pid>.sock` in the existing 0700
  runtime directory (0600 socket, peer-UID check). It accepts one bounded
  JSON request and answers `ok`, `not-mine` or `error`.
- When `term attach`/`term --ssh` starts inside a term pane and the source and
  target values are present, the CLI asks local client sockets whether one of
  them currently displays the source pane as its active pane. A matching
  window validates the target by attaching to it; only then does it detach the
  current session.
  If no window claims the request, the command falls back to the existing
  new-window behavior. Old binaries and old cores keep working: the env is
  absent or no listener exists, so the fallback runs.
- The window keeps a stack of previous attachments. Closing the attached view
  (`cmd+alt+w`), or the attached session ending, detaches it and reattaches
  the previous session. Closing the process (`cmd+q`) still closes every
  window; the stack is not restored.
- `term attach --destroy` marks the attached session disposable. The GUI sends
  `DELETE_SESSION` over the attach connection when the view is detached or the
  window closes. The flag is explicit; nothing is destroyed by default.
- A session swap is all-or-nothing: the new connection is dialed and attached
  before the old connection is dropped, so a failed SSH login leaves the
  current window untouched.

## Security

- The endpoint is a Unix socket in the per-user runtime directory, created
  with the same 0700/0600 and peer-UID rules as the core socket. There is no
  TCP or network listener.
- A same-UID process can already attach to any session and run `ssh`; the
  endpoint grants no new authority. Requests are bounded, time-limited and
  never execute captured terminal text.
- `--destroy` uses the existing `session-delete` feature and is reachable only
  from a local same-UID request or an explicit command line.

## Consequences

Benefits:

- `term attach` from a pane reuses that window; no taskbar duplicate and no
  orphan pane showing the command.
- The previous session keeps running in the core; returning is one action.
- Works for local and SSH targets, and falls back cleanly when either side is
  old or the source pane has no local window.

Costs:

- A GUI process now owns one extra socket and accept loop.
- Only a GUI window on the same host as the CLI can be found. Attaching from a
  remote pane to another remote session still opens a new window.
- A remote same-window attach runs ssh in the GUI process, which may have no
  controlling terminal; password and host-key prompts need a terminal, so
  key-based authentication is expected there.
- If several clients display the same shared session, the window with the
  source pane active is chosen; several equally active viewers are not
  disambiguated.
- The window's session stack is UI state; it is not persisted across a client
  restart.
- `cmd+alt+w` pops an attached view instead of closing the window while the
  stack is non-empty; a second press closes the window.
