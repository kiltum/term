# 0021. Shared sessions and attachment capabilities

- Status: accepted
- Date: 2026-11-23
- Supersedes: partially [0016](0016-agent-control-and-mcp.md) (one-controller rule)

## Context

The current model has one **controller** per session. That single role gates
four different things: typing, resizing, the query baseline and the session's
active tab. Observers may read but not type, and the desktop UI does not even
have an observer mode: attaching an explicit id owned by an agent fails.

Two needs make the role split necessary:

- **Agents.** The valuable workflow is "the agent types in my session while I
  watch, then I take over". Today an agent must own the session exclusively;
  the UI cannot watch it, or vice versa.
- **`screen -x`.** Two interactive clients (`screen -x`, tmux attach from a
  second workstation, a desktop window plus a TUI) want to type into the same
  session. The terminal data path already tolerates interleaved input; the
  restriction is policy, not mechanics.

Resize is the only genuinely conflicting operation: a PTY has one grid. Input,
view and transfer do not conflict.

Constraints:

- Local clients are same UID; the core is not a multi-user security boundary.
  Terminal output still cannot issue any of these commands.
- Old clients (mode 0 controller / mode 1 observer) must keep working against a
  new core and vice versa.
- The session's active tab is currently core state; the client mirror already
  receives damage for every pane in the session, so a per-client view costs no
  new streaming.

## Decision

Split the controller role into capabilities on an attachment:

- **input** — may send `PANE_INPUT`.
- **resize** — participates in the session grid and supplies the query
  baseline.
- **transfer** — may use the file-transfer feature (ADR 0022).
- **view** — always per client: active tab, active pane, scroll position and
  selection. The core keeps a "last active" hint only for session previews.

### Attach modes

The `Attach` message already carries a mode byte, so no layout changes are
needed. New values are feature-gated by `shared-session` v1:

| Mode | Meaning |
|---|---|
| 0 | controller: input + resize (legacy, unchanged) |
| 1 | observer: read-only (legacy, unchanged) |
| 2 | shared input: input, no resize |
| 3 | shared interactive: input + resize |

Old cores reject modes 2/3 as invalid, so clients send them only after
negotiating `shared-session`. Old clients continue to send 0/1 and see today's
behavior.

### Authorization

- `PANE_INPUT` is allowed for modes 0, 2 and 3; denied for 1.
- `SET_PANE_SIZE` is allowed for modes 0 and 3. With several resize-capable
  attachments the session grid is the **smallest** requested grid per pane
  (tmux behavior), so a small window cannot be clipped; cell pixel metrics
  come from the most recent resize client (they are only XTWINOPS hints).
- `SET_QUERY_BASELINE` is accepted from resize-capable attachments; the last
  one is used for terminal query replies.
- `SET_ACTIVE_TAB`/`SET_ACTIVE_PANE` update only the session hint used for
  picker previews. A `shared-session` client does not send them for its own
  tab switching; it keeps its view locally. Old clients keep the old behavior.
- `DELETE_SESSION` remains a deliberate destructive command, allowed from an
  input-capable attachment with explicit user confirmation (the picker's `d`,
  `y`), never from terminal output.
- Multiple input clients are ordered per message: bytes from different clients
  may interleave between `PANE_INPUT` messages, never inside one.

### Defaults

- Desktop UI: mode 3 (input + resize); `term attach --read-only <id>` attaches
  mode 1.
- TUI: mode 0 on a free session, mode 2 against a controlled one on a shared
  core, and mode 1 on an older core.
- Agents/control: mode 2 for sessions they create; observer (1) when attaching
  to a session they do not own, unless the user explicitly grants input.
- The picker and `term attach <id>` can attach to a session that already has
  clients; a session is "attached" for listing purposes when it has any
  input-capable attachment. The frozen `SessionSummary.Controllers` field keeps
  counting resize-capable attachments (0 = no geometry owner).

### Compatibility

`shared-session` v1 is advertised by the core and by new clients. Without it,
the core enforces the old single-controller rules and clients use the old
modes. No baseline message layout or meaning changes.

## Consequences

Easier:

- a UI can watch and join an agent session, then take over;
- `screen -x`-style shared typing works, including a desktop and a TUI;
- observers can browse tabs and panes independently;
- controller promotion becomes a capability change instead of a special case.

Harder:

- resize arbitration exists (smallest grid) and must be tested with clients of
  different sizes, attach/detach and pane topology changes;
- query replies now have a "which client's baseline" policy;
- the core's authorization matrix grows; tests must cover every mode;
- documentation and ADR 0016's one-controller rule are superseded.

Giving up: cross-UID sharing and any claim that only one client can type.
Same-UID processes were already trusted; terminal output still cannot type.

## Alternatives considered

- **Keep one controller and add promotion.** Solves observation but not
  simultaneous typing, and still blocks the UI from watching an agent.
- **Per-session input leases.** More policy than needed: input does not
  conflict; only geometry does.
- **One controller for geometry, explicit "shared input" sessions only.**
  Rejected as the default: users expect `screen -x` behavior, and the safe
  read-only mode remains available.
- **Separate view state in the core per client.** Rejected: view is client
  preference; the core only needs a preview hint.
