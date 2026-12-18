# 0024. Cross-version core, worker and GUI lifecycle

- Status: accepted
- Date: 2026-12-18
- Extends: [0020](0020-graceful-core-handoff.md)

## Context

Users keep shells, builds and agents running for days while replacing the
`term` binary. GUI, core and pane workers can therefore be different builds at
the same time. The protocol minor stayed at 4 across the 1.1.x releases, so the
old handoff trigger (`core.minor < launcher.minor`) never migrated a running
core on a patch update. Old cores and their workers kept running from old app
bundle paths (often already removed after an AppTranslocation cleanup), and new
panes could be spawned from a stale executable path.

Workers are deliberately independent of their parent process after a handoff:
their original core exits and the process is reparented to launchd while the
new core keeps the worker channel. Parent PID is therefore not a lifetime
signal. The worker channel (EOF), plus an explicit heartbeat for detecting a
silently lost core, is the source of truth.

## Decision

### Core update trigger

The core advertises its build identity in `HELLO_OK.core_version`:
`version.BuildIdentity()` (release version plus short commit when stamped).
A launcher attempts a graceful handoff when the protocol minor is older **or**
the running core's release is older than this binary (patch updates included).
Same-version legacy cores without a build suffix are replaced once by a
stamped build; two stamped builds of the same release are not swapped back and
forth. A newer core is never downgraded by an older launcher.

The launcher waits for the new core's build identity, not merely a compatible
protocol minor, before treating the takeover as complete and attaching.

### Handoff compatibility

`HANDOFF_STATE` version 1 is a frozen compatibility contract. New fields are
optional JSON members and old peers ignore unknown members. In particular
`worker_pids` (added in 1.1.14) is optional: a new core adopts a v1.1.0+
worker without it. The worker itself still kills its PTY group on
`WORKER_SHUTDOWN` or channel EOF; missing PIDs only disable the new core's
last-resort group kill for a wedged adopted worker.

Workers from before `core-handoff` (v1.0.x) cannot be adopted and remain on
the old core; the launcher logs that a restart is needed when their sessions
end.

### Worker protocol baseline

The worker message set present in v1.1.0 (`WORKER_*`, protocol major 1) is the
frozen baseline. A new core must be able to drive an old worker, and a new
worker must accept an old core's subset. Additive worker messages or payload
fields are gated by features negotiated in `WORKER_INIT`/`WORKER_READY`; an
old worker is never sent an optional command it did not advertise. The core
advertises its own feature set in `WORKER_INIT.features` and validates the
worker's protocol major in `WORKER_READY`.

### Worker lifetime and descriptor hygiene

- The worker channel is the lifeline. Workers do not use parent-PID checks.
- Socketpair descriptors and the inherited worker fd 3 are close-on-exec, so
  shell children and their descendants never inherit the core channel.
- New workers arm a watchdog on the first `WORKER_PING` from the core. If the
  core goes silent for too long after that, the worker closes its PTY/child and
  exits. Workers spawned by cores before v1.1.0 (which do not send pings) stay
  on the channel-EOF path.
- Core-side heartbeats continue to probe adopted workers; a missed probe is
  logged rather than killing a slow live child.

### GUI

The GUI remains a stateless client. New and old GUIs attach to any compatible
core through major.minor plus feature negotiation; they never own session
lifetime. A GUI that survives a core handoff reconnects using the existing
reattach flow.

## Consequences

- Updating any 1.1.x binary replaces the core and adopts its 1.1.x workers;
  old workers keep their code until their pane ends, as required by 0020.
- New panes after an update are spawned by the new core binary path.
- Old workers do not get the watchdog retroactively; they rely on channel EOF
  and the corrected descriptor hygiene. Remaining orphan workers from older
  releases must be terminated explicitly.
- Future protocol additions must preserve the v1 handoff blob and the v1.1.0
  worker baseline, or introduce a new feature/version.
