# 0019. Force-delete a session from the picker

- Status: accepted (implemented)
- Date: 2026-11-21

## Context

The GUI session picker lists sessions that can be attached to or created. It
cannot remove one: closing a session means attaching a controller, typing the
shell's exit command (or Ctrl+D) and waiting. If a program in the session is
wedged, or the shell ignores the signal, that path never completes. The user's
current workaround is to start another session, find the process with `ps ax`,
kill it, return to the picker and press Ctrl+D.

The one-controller rule is the obstacle. An active session has one controller;
another client may only attach as an observer, and `CLOSE_TAB`/`CLOSE_PANE`
require the controller role. The picker is not attached at all.

## Decision

Add protocol minor 1.3 and the `session-delete` feature with one message:

- `DELETE_SESSION { session_id }` (client → core).

A client advertises `session-delete`. The core accepts the message from any
client that negotiated it, regardless of which client controls the session:

1. stop every worker in every tab (the normal shutdown path, including the
   process-group kill for descendants);
2. remove the session, its tabs, panes and attachments from the workspace;
3. forget its per-session config and report its last directory;
4. send `SESSION_CLOSED` to every client attached to it (those windows close)
   and the same message to the requester as an acknowledgement;
5. leave the core running when no sessions remain, so the picker can create a
   replacement.

The picker binds this to `d` with a `y`/`N` confirmation. It sends the request
on a short-lived connection (the same pattern as picker rename), so the
existing listing/attach connection is untouched and it works over SSH.

An older core has no feature and replies `unsupported_feature`; the picker
shows that error. An older client never sees the message.

## Security

This is a deliberate, narrow exception to the per-session authorization rule,
not a new trust boundary. The core still accepts only same-UID clients over its
`0600` Unix socket with peer-credential checks. A program running in a pane
already has the user's UID and can signal or kill processes directly; the
message makes the intended recovery path explicit and auditable instead of
requiring `ps` + `kill`.

The exception does not apply to input, resize, close-tab, topology or history.
`DELETE_SESSION` is feature-gated, confirmed in the UI, and cannot be produced
by terminal output or by a worker event. The decision is recorded here so the
controller rule is not weakened by accident elsewhere.

## Alternatives

- **Attach as controller and close.** Impossible while another client is the
  controller; the attach is observer-only.
- **Take the controller role and close.** Breaks the one-writer rule, and the
  previous controller would lose input without knowing why.
- **Signal the worker PIDs from the picker.** Needs process discovery, races
  with respawns, and the core would treat it as a crash rather than a clean
  removal.
- **Only recover through Ctrl+D.** Fails exactly on the wedged programs this
  feature targets.
- **A CLI-only command.** Useful later (`term ctl delete`), but the picker is
  where the user stands when the session is stuck.

## Consequences

- Protocol minor 3; the feature registry and message tables document the
  exception.
- The picker gains one destructive action with a confirmation; the footer
  shows the target session id.
- Attached windows receive `SESSION_CLOSED` with the reason "session deleted"
  and close normally.
- Tests cover feature gating, the acknowledgement, the attached-client
  notification and session removal.
