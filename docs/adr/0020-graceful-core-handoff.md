# 0020. Graceful core handoff and worker adoption

- Status: accepted
- Date: 2026-11-23
- Supersedes: extends [0015](0015-process-architecture.md)

## Context

The per-user core is detached and long-lived: it survives UI exits and app
updates until its last session ends. A pane worker owns the PTY and the
`vt.Screen`; its core channel is an inherited socketpair, and a worker exits
when that channel closes.

Users keep long builds and agents running for hours. Installing a new version
must not end those sessions. Today a new client simply talks to the old core
(or refuses), and the old core cannot hand its workers to a new process because
nothing can reconnect to an inherited fd. The worker protocol is documented as
"core and worker ship together", which stops being true the moment the core is
updated while old workers keep running.

Constraints:

- Workers are the only processes holding PTYs and terminal state. Core state
  (topology, names, session config, IDs) is small; terminal state is not
  duplicated in the core.
- The local hop is a same-UID Unix socket; remote attach is SSH stdio to the
  same socket path, so a handoff is always between two processes on the core's
  host.
- A handoff must fail safely: if the new core dies mid-way, the old core and
  its sessions must still work.
- Client presentation config and clients' own state never move through a
  handoff.

## Decision

Introduce a **two-phase core handoff** and **worker adoption**.

### Units of update

- **Core: hot.** A new core takes over sessions without ending PTYs or workers.
- **UI: relaunch and reattach.** Sessions never lived in the UI; quitting and
  reopening after an update is enough.
- **Worker binary: old until the pane ends.** A live pane's PTY and screen are
  not migrated in this design. The long-running task keeps its old worker; a
  security-critical worker fix can offer an explicit "restart this pane" which
  ends that pane's child. Migrating a live pane (PTY master fd plus complete
  `vt` state) is a separate future feature.

### Handoff sequence

1. A new launcher (`term`, a new app bundle) sees a live core whose protocol
   minor is older. It starts the new binary in `__takeover` mode with the
   socket path.
2. The takeover process connects to the core socket and requests `HANDOFF`.
   The socket's same-UID peer check is the authorization (a same-UID process
   can already control the core); the core refuses if another handoff is in
   progress.
3. Old core: stops accepting new connections, sends `HANDOFF{retry_after}` to
   attached clients, and quiesces every worker (`WORKER_QUIESCE` →
   `WORKER_QUIESCED`). A quiesced worker stops writing frames but keeps parsing
   its PTY and keeps its state.
4. Old core sends a versioned `HANDOFF_STATE` message over the handoff
   connection: session/tab/pane topology, names, ratios, session config, last
   cwd, query baseline, per-pane program-status counters, the ID allocator and
   the core epoch. In the same Unix-socket message it passes the listening
   socket fd and every worker's core-side fd with `SCM_RIGHTS`.
5. New core installs the state, sends `WORKER_ADOPT` to each worker (new
   limits/features; the worker keeps its PTY and screen), starts accepting on
   the inherited listen fd, and sends `HANDOFF_ACK`.
6. Old core closes its fd copies, stops its remaining services and exits. If
   an ack does not arrive before the deadline, it sends `WORKER_RESUME`, resumes
   accepting, and clients retry against the old core.
7. Clients reconnect to the same socket path and reattach by session id. Full
   snapshots come from the adopted workers; clients reset per-pane program
   sequence state on attach.

The path stays valid because the new core accepts on the inherited listening
fd rather than rebinding it.

### Worker protocol becomes a compatibility contract

The worker protocol gets the same treatment as the client protocol: a frozen
baseline, major.minor plus named features, and additive changes only. This is
required in both directions:

- a new core adopts workers started by an older core;
- an old core, whose bundle path now resolves to new binaries, may spawn a new
  worker for a new tab or split.

Old workers are never sent an optional command they did not advertise.

### Client reconnect

Clients treat `HANDOFF` (and a retryable transport loss) as a reconnect, not as
the end of the window:

- keep the window, its fonts/theme/scroll and its session id;
- redial with backoff and reattach;
- close the window only on `SESSION_CLOSED` when the session is really gone.

The reconnecting client reattaches with the same session id and its previous
mode; roles are re-established by the attach, not carried over the handoff. A
stable per-client token that lets an agent prove it is the same process (and
reclaim roles after an interruption without a new attach) is a future
optimization, not required for the handoff.

### Remote

Handoff is server-local; `SCM_RIGHTS` does not cross SSH. A client triggers it
through the tunnel, but the remote `term-headless` must already be updated on
disk. The new remote proxy starts the takeover; clients reconnect through a
fresh proxy. Remote upgrades are therefore "update the server package, then
upgrade the core", never "the client pushes a binary".

### Bootstrap

Workers from before this feature cannot be adopted: they do not know
`WORKER_QUIESCE`/`WORKER_ADOPT`. The first release carrying the handoff still
ends or waits for sessions from that older core; from then on updates are
graceful. Release notes must say so once.

## Consequences

Easier:

- update the core and UI while builds, agents and shells keep running;
- a failed takeover is recoverable because the old core still owns the
  workers until the ack;
- one worker protocol contract also covers new workers spawned by an old core;
- clients gain transparent reconnect, useful for SSH drops and GPU/window
  restarts, independent of updates.

Harder:

- worker lifecycle is no longer trivial: quiesce/resume/adopt states, fd
  ownership and two-phase commits must be tested with crash injection;
- the core must accept workers from older versions indefinitely;
- handoff state and IDs must be migrated carefully (program-status sequence,
  ID epoch, attachments);
- session/client state that is not transferred (pending policy/history
  requests, attachment roles) must fail cleanly and be re-established.

Giving up: live migration of a pane's worker code; cross-host migration of a
core; adoption after a core crash unless the new core can reach the old fds
(a later supervisor feature).

## Alternatives considered

- **Kill the core and let sessions die on update.** Rejected: the
  architecture exists to keep sessions alive.
- **Run one core per app version and keep old sockets.** Rejected: sessions
  are tied to a core/socket; clients would need to discover and list several
  cores, and the old core still owns the workers.
- **Serialize the whole core (in-process panes) and restore it.** Rejected:
  PTYs cannot be recreated; moving fds and screen state would be the same
  handoff with much more state and no clean ownership unit.
- **Wait until no sessions remain before updating.** Rejected: defeats the
  long-task requirement.
- **Transfer only topology and let the new core spawn new workers, replaying
  output.** Rejected: the child processes and scrollback would be lost.
