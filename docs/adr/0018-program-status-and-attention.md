# 0018. Program status (OSC 7501) and attention effects

- Status: accepted (phase 1 implemented)
- Date: 2026-11-18
- Supersedes: the unused `agent-status` placeholder in ADR 0015's protocol plan

## Context

Two attention needs meet in the terminal:

1. **A program that knows what it is doing wants to say so.** Builds,
   deployments, package managers and coding agents alternate between working,
   waiting for the user and finishing. Today the terminal can only infer this
   from output heuristics or overloaded window titles. `OSC 9;4` carries a
   percentage but no identity or reason; desktop notifications are one-shot
   events with no current-state memory.
2. **A user wants a bell without audio.** BEL is already handled, but only as
   an optional system beep. Users who mute audio want the same attention signal
   visually.

Rex has published the **Program Status Protocol (OSC 7501)** as a generic
terminal contract: a program reports `idle`, `working`, `done`, `blocked` or
`error`, optionally with `kind`, `progress`, `app`, `title`, `msg` and a record
path. The terminal owns presentation. The condensed specification is in
[../reference/osc-7501-program-status.md](../reference/osc-7501-program-status.md)
(canonical source: Rex Docs, revision 0.4).

The repository already reserves an `agent-status` feature name and an
`EventAgentStatus` event kind, but nothing produces or consumes them. OSC 7501
is a better-defined contract for the same slot.

The two features are related but not the same: BEL is a **one-shot attention
request**, while a status record is **persistent state**. The visual bell should
answer BEL; status changes are shown as indicators, not as bells.

## Decision

### Adopt OSC 7501 for program status

Implement the protocol in layers, keeping the existing ownership rules:

- **`vt` owns the records.** OSC 7501 parsing, validation, record storage,
  parent/child clearing, `app` inheritance, limits and the feature-detection
  reply live in the pure terminal core, per `vt.Screen` (one terminal = one
  pane). Records are session state, not client presentation.
- **Lifetime hooks stay in the terminal core.** RIS clears every record;
  DECSTR keeps them; alternate-screen switching has no effect. OSC 133 `A`
  drops `working` and `blocked` records (and MAY drop `idle`). The worker calls
  a screen method when its child exits to drop `working`/`blocked`; `done` and
  `error` survive both.
- **Workers report changes, cores cache aggregates, clients render.** A
  `ProgramStatus` change becomes a structured worker event; the core caches the
  current records per pane for listings and forwards changes to clients that
  negotiated a new `program-status` feature. Clients own tab/picker markers and
  any optional effects.
- **Retire the placeholder as a contract, keep the baseline kind.** Nothing
  ever produced `agent-status`. The `EventAgentStatus` kind stays reserved in the
  1.0 baseline so existing wire numbers do not move, but it is not advertised or
  produced; `program-status` is the supported contract.

### Listing and picker integration

A client that is not attached to a session (the session picker, `term ls`)
cannot receive pane events. Add a feature-gated listing message
(`LIST_SESSION_PROGRAM` → `SESSION_PROGRAM_LIST`) that reports a bounded
aggregate per session: the root record when present, the most urgent child
state (`blocked` > `error` > `working` > `done` > `idle`), record counts by
state and the nearest message/title. It is a separate message so the 1.1
`SessionMeta` layout stays frozen, matching the protocol's additive rule.

### Presentation

- **Tab bar:** a marker on each tab reflecting its panes' aggregate state:
  working (spinner/activity), blocked (needs attention), done, error.
- **Session picker and `term ls`:** the same aggregate as a short state column
  with the nearest `msg`; previews and titles continue to come from
  `session-metadata`.
- **No automatic notification or sound from status changes in phase 1.** A
  status change updates indicators only. Status-triggered desktop notifications
  or the visual bell can be added later behind an explicit config option; the
  one-shot BEL path must not become a firehose of persistent-state noise.
- **Window title:** the client may prefix a short state marker to the OS
  window title (so a single-tab session shows status when the tab strip is
  hidden). It never replaces the application's OSC 0/2 title text.

### Visual bell (implemented with this ADR)

Add `[bell] visual` next to the existing `[bell] sound`:

- Both default to the current behavior: `sound = true`, `visual = false`.
- BEL plays whichever outputs are enabled, gated by the existing per-client
  bell rate limiter. `sound = false, visual = true` is the muted-terminal
  configuration; both false silences BEL.
- The visual bell is a short, translucent full-window flash that fades out
  (about 140 ms). It is a client effect and applies to the window that received
  BEL; no core or protocol change is involved.
- Program status does **not** trigger the visual bell in phase 1.

### Protocol shape (proposed)

- The worker sends `WORKER_PROGRAM` with its complete record set after `vt`
  marks the pane dirty, at most once per output frame. Each applied report
  still replaces the addressed record exactly as the specification requires,
  but per-report events never reach the wire.
- The core caches the set, assigns a monotonic per-pane `seq`, and sends
  `PANE_PROGRAM` full states to feature clients. Clients replace their per-pane
  map and ignore a state whose `seq` is older than the last applied one, so
  attach replay and live updates commute and an event storm cannot detach the
  UI.
- Feature name `program-status`, first shipped in the next additive minor
  (1.2). The core advertises it; events are sent only to clients that did.
  Unknown state or kind values are validated in `vt` and never reach the wire.
- Aggregate listing messages are behind the same feature.

### Security and limits

Apply the specification's limits and ownership rules exactly:

- whole sequence ≤ 4096 bytes; key ≤ 16; `msg` ≤ 2732 encoded / 2048 decoded;
  `title` ≤ 256/192; `app` ≤ 32; id ≤ 128 bytes, 32 per segment, 8 levels;
  256 records per terminal with least-recently-updated eviction.
- A report that breaks a limit, has invalid base64, contains a control
  character in decoded text, or has an unrecognized `state` is discarded
  whole; nothing is applied.
- Unknown keys/pairs are ignored; malformed pairs are skipped; unknown ids are
  ignored rather than treated as root.
- The only reply is feature detection, built from fixed lists and never from a
  report. Titles/messages are never echoed.
- Text shown outside the grid (tab bar, picker, listings) is sanitized with
  `policy.SanitizeText` (controls and bidi formatting stripped) and truncated.
  Status text is never interpreted as markup or executed.
- `vt` must not allocate per byte or retain unbounded strings; records are a
  bounded map with a small LRU counter. This follows the existing `vt`
  invariants and gets a `FuzzProgramStatus` target.

### Relationship to existing sequences

- **OSC 9;4:** not mapped initially. If mapped later, mapping must stop after
  the first real OSC 7501 report until RIS, because a mapped report would wipe
  out `kind`/`msg`.
- **OSC 9/99/777:** unchanged one-shot notifications; no automatic conversion
  to/from program status in phase 1.
- **OSC 133:** the existing prompt events drive `working`/`blocked` aging;
  no new shell integration is required.
- **BEL:** unchanged one-shot attention; visual/audible policy is independent
  of status.

## Consequences

Benefits:

- Programs can report structured state that survives process exit for `done`
  and `error`, so users can find finished work.
- The picker and tab bar can show “working / needs you / done / failed” without
  heuristics or title parsing.
- One well-defined contract replaces the unused agent-status placeholder.
- The visual bell gives a muted-terminal option with no core involvement.

Costs and limits:

- `vt` grows a stateful record store and its first sticky, bounded map with
  eviction; tests must cover replacement, inheritance, clearing and limits.
- Workers and clients need a new event and per-pane record mirror; listings need
  another gated message.
- Status is only as good as the programs that report it; shell/agent adoption
  is outside the terminal.
- Phase 1 deliberately does not notify on blocked/done; users who expect
  desktop alerts from agents may ask for an opt-in option later.
- A status record can contain secrets in `msg` (same as captured scrollback).
  It is bounded, sanitized for display and never persisted by the terminal;
  agents must still treat displayed text as sensitive.

## Alternatives considered

- **Heuristics from titles/output.** Rejected: fragile, locale-dependent and
  cannot distinguish “waiting for the user” from “still working”.
- **Build on OSC 9;4.** Rejected as the primary contract: no message, identity
  or blocked state, and its number collides with iTerm2 notifications.
- **Keep the ad-hoc `agent-status` event.** Rejected: it has no record model,
  no limits and no standard programs will target it.
- **Core owns records.** Rejected: the core does not parse terminal output, and
  records belong to the terminal state that workers own.
- **Client-side parsing of OSC 7501.** Rejected: clients are not in the output
  path, and unattached sessions/lists still need the state.
- **Visual bell for status changes.** Rejected for phase 1: it conflates a
  one-shot request with persistent state and would spam the user; indicators are
  the right first surface.
- **Extending `SessionMeta` with status.** Rejected: it would change a shipped
  1.1 layout; a separate feature-gated listing keeps additive compatibility.

## Implementation plan

### Phase 0 — visual bell (this change)

- `[bell] visual` config, default, commented dump, example config, docs.
- Client flash overlay, bell rate limiter shared with the audible path, unit
  tests for the fade curve and muted/enabled behavior.

### Phase 1 — core protocol and indicators (implemented)

1. `vt/program_status.go`: parser, validation, records, LRU eviction, inheritance,
   clear subtree, query reply, lifetime hooks; golden and unit tests; a fuzz
   target. Add the `OSC7501` row to `docs/PROTOCOL.md` and the coverage registry
   when the test exists.
2. Worker: map applied reports and removals to `protocol.PaneEvent`; call the
   screen's process-exit hook before `WORKER_EXIT`.
3. Protocol: `program-status` feature, `WORKER_PROGRAM`/`PANE_PROGRAM`
   full-state messages, aggregate listing messages; codecs and fuzz seeds.
   Leave the `agent-status` baseline kind reserved but unused.
4. Core: cache per-pane records, route events by feature, answer the listing
   request, expose aggregates.
5. Client: per-pane record mirror, tab markers, picker/`term ls`/MCP status,
   sanitized `msg` display.
6. Tests: parser goldens, limit/fuzz tests, worker/core event round-trips,
   client mirror and rendering, server integration with a real PTY that emits
   OSC 7501, and a two-client feature-negotiation case.

### Phase 2 — optional attention (planned)

- Opt-in map from `blocked`/`done`/`error` transitions to desktop notification
  and/or visual bell, rate-limited and off by default; decide the config shape
  (`[attention]` or extending `[notifications]`/`[bell]`). Phase 1 deliberately
  leaves this off; status is shown by tab/window markers, the picker, `term ls`
  and MCP listings.
- OSC 9;4 mapping and a possible “inbox” view of finished records.

## Open questions

- Does the picker aggregate by session or list every non-root record? Phase 1
  uses the aggregate with counts; a full record list would need its own
  message.
- Should the tab marker show `done` for a background tab until the user focuses
  it, mirroring the specification's “user has not seen it” wording? Proposed:
  yes, cleared when the tab is focused (client-local, not another wire state).
- Should `term ctl capture --json` / MCP expose the record set for agents?
  Proposed: expose the aggregate in listings now; a per-record tool later.
- Whether to ever reuse the reserved `agent-status` name or remove it in a
  future major. Proposed: leave it unused; `program-status` is the contract.
