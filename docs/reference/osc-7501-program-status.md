# OSC 7501 — Program Status Protocol

Reference copy for implementation. Canonical source: **Rex Docs, “Program Status
Protocol (OSC 7501)”**, revision 0.4 (2026-10-10),
<https://www.superlogical.com/rex/docs/build/program-status> (retrieved
2026-11-18). This file condenses the normative content and records the limits;
the canonical page wins if they differ.

## Purpose

A program tells the terminal what it is doing — `idle`, `working`, `done`,
`blocked`, `error` — and why. The protocol carries state only; how it is shown
(tab indicator, picker marker, notification, …) is the terminal's decision.

```text
ESC ] 7501 ; pairs ST
ESC ] 7501 ; ? ST          feature detection
```

`ST` is `ESC \` or `BEL` (`0x07`).

## Syntax

```text
pairs    := pair (":" pair)*
pair     := key "=" value
key      := [a-z]+
value    := [A-Za-z0-9_.,+/=-]*
```

- The body is `key=value` pairs separated by `:` only. `:` and `;` cannot
  appear in values, so nothing needs escaping.
- Whitespace around keys and values is removed.
- A malformed pair (no `=`, empty key, outside the value set) is skipped; the
  rest of the report is still processed.
- Unknown keys MUST be ignored; that is the extension mechanism.
- A repeated key: the last value wins.
- `msg` and `title` values are standard base64 of UTF-8, padding optional. The
  decoded text MUST NOT contain control characters (U+0000–U+001F, U+007F,
  U+0080–U+009F), including newline and tab.
- A report is discarded **whole** (nothing applied) if it exceeds a limit, if
  base64 decoding fails, or if decoded text contains a control character.

## Records and ids

```text
id      := segment ("/" segment)*
segment := [A-Za-z0-9_.+-]{1,32}
```

- A report without `id` addresses the **root** record. A single-status program
  uses only the root record.
- Each report **replaces** its record completely: keys absent from the report
  are absent from the record afterwards. Programs that want `app`/`title` on a
  record include them in every report.
- An id that does not match the grammar is ignored (never falls back to root).
- `/` gives parent/child relationships (`build/test` is a child of `build`).
  A parent need not exist. Terminals MUST use it for `clear` subtree removal
  and `app` inheritance, and MAY use it for grouping.
- Root and child records coexist (a program can be idle at its prompt while a
  worker record is blocked).
- Records belong to the terminal, not to a screen: primary/alternate screen
  switching has no effect. RIS clears every record; DECSTR does not.

## States

| `state` | Meaning | Lifetime |
|---|---|---|
| `idle` | At rest, waiting for the user's next instruction. | Until replaced or cleared. |
| `working` | Running; may carry `progress`. | Until replaced, cleared, process exit, or next shell prompt. |
| `done` | Finished; result is ready and the user has not seen it. | Until replaced or cleared. Survives process exit and shell prompt. |
| `blocked` | Cannot continue until the user acts; `kind` says what, `msg` says why; may carry `progress`. | Same as `working`. |
| `error` | Failed and stopped. | Same as `done`. |
| `clear` | Not a state: removes the addressed record and every record beneath it. With no `id`, removes every record on the terminal. | — |

`state` is required. A report without `state`, or with an unrecognized value,
is ignored (a future state must never degrade to `idle`).

When the user interrupts/cancels, a program SHOULD report `idle`. A program that
exits immediately SHOULD report `done` or `error` first so a record is left for
the user.

There is no heartbeat; terminals MUST NOT require re-sending. When the process
attached to the terminal exits, or a new shell prompt begins (OSC 133 `A`), the
terminal MUST drop `working` and `blocked` records and MAY drop `idle`. `done`
and `error` survive both. The terminal decides when to stop showing them (for
example when the user returns and presses a key).

## Keys

| Key | Value | Notes |
|---|---|---|
| `state` | `idle` \| `working` \| `done` \| `blocked` \| `error` \| `clear` | Required. |
| `id` | path, see above | Absent means the root record. |
| `kind` | `permission` \| `question` \| `auth` | With `blocked` only; ignored otherwise. Unrecognized is treated as absent. |
| `progress` | integer 0–100 | With `working` or `blocked`; ignored otherwise. Absent means indeterminate. Anything else is absent. |
| `app` | `[A-Za-z0-9_.+-]{1,32}` | Stable program id for grouping/icons/filtering, not a label. A record without `app` inherits from its nearest ancestor with one. Invalid value = absent. |
| `title` | base64 UTF-8 | Short label for the record (root's label is normally the window title). |
| `msg` | base64 UTF-8 | One human-readable line: what the record is doing/waiting for/finished. Terminals MAY shorten it and MUST NOT infer meaning from it. |

## Feature detection

```text
program  → OSC 7501 ; ? ST
terminal → OSC 7501 ; ?:states=idle,working,done,blocked,error:kinds=permission,question,auth ST
```

Detection is optional. A supporting terminal MUST reply; it MAY list the states
and kinds it accepts. A reply without `states` means exactly the five baseline
states; without `kinds`, exactly the three baseline kinds — those lists are
fixed and never change. Programs ignore pairs they do not know. A program with
no reply within its own time limit treats the protocol as unsupported; it can
send `CSI c` after the query because every terminal answers that first.

## Security

Everything in a report is untrusted input from a program that already controls
the screen.

- Refuse a report whose decoded `msg`/`title` contains a control character; do
  not treat either as markup; strip bidi overrides and invisible formatting when
  showing them outside the grid.
- The only bytes written back are the feature-detection reply, which contains
  nothing from any report. Ids/titles/messages are never echoed and there is no
  way to read records.
- Anything shown from a record SHOULD name the terminal it came from, so one
  program cannot impersonate another terminal's program.
- Rate-limit anything a record causes outside the terminal (notifications,
  sounds).

## Limits

Every limit is a hard cap; check every pair before touching stored state. A
report that breaks a limit is discarded whole. Terminals MAY use lower limits.

| Item | Limit |
|---|---|
| Whole sequence, OSC through ST | 4096 bytes (largest legal report < 3300) |
| Key length | 16 bytes |
| `msg` | 2732 bytes encoded, 2048 decoded (check encoded first) |
| `title` | 256 bytes encoded, 192 decoded |
| `app` | 32 bytes |
| `id` | 128 bytes total, 32 per segment, 8 levels deep |
| Records per terminal | 256 (must support at least 64); evict least-recently-updated when full |

## Relationship to other sequences

- **OSC 9;4** (progress): only busy/percentage/error, no identity or message,
  and it collides with iTerm2's notification OSC 9. A program may send both. A
  terminal MAY map OSC 9;4 to the root record, but because reports replace a
  record, that mapping must stop once a real OSC 7501 report arrives (until the
  next full reset).
- **OSC 9 / 99 / 777** (notifications): one-time events with no current-state
  memory; a terminal MAY notify on a record change.
- **OSC 133** (shell integration): prompt/command boundaries only; used by this
  protocol to age out `working`/`blocked` records at the next prompt.
- **OSC 0/2** (window title): unstructured; not machine-readable status.
- **OSC 21337** (iTerm2 session status) and **OSC 9999** (Orca): earlier
  presentation-oriented attempts; not adopted.

## Examples

```text
OSC 7501;state=working:app=brew:msg=SW5zdGFsbGluZyB1cGRhdGVz ST   # Installing updates
OSC 7501;state=blocked:kind=auth:app=brew:msg=UGFzc3dvcmQgcmVxdWlyZWQ= ST
OSC 7501;state=done:app=brew:msg=VXBncmFkZWQgMTIgcGFja2FnZXM= ST

OSC 7501;state=working:app=deploy:msg=RGVwbG95aW5nIHYyLjQuMQ== ST
OSC 7501;state=working:id=us-east:title=VVMgRWFzdA==:progress=40:msg=UHVzaGluZyBpbWFnZQ== ST
OSC 7501;state=done:id=us-east:title=VVMgRWFzdA==:msg=SGVhbHRoeQ== ST
OSC 7501;state=clear:id=us-east ST
```

Every report repeats `app` because a report replaces its record. Child records
inherit `app=deploy` from the root while displayed. Both the root `working` and
the child `blocked` can be true at once; the terminal decides what to show.

## Revision history (canonical)

- 0.4 (2026-10-10): feature reply may list states/kinds; control-character
  refusal and `app` rationale; terminfo removed.
- 0.3 (2026-10-07): absent `progress` = indeterminate; reports may skip
  detection.
- 0.2 (2026-10-06): MUST NOT/keyword clarifications.
- 0.1 (2026-09-28): initial draft.
