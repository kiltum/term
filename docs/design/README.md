# M6 design documents

Status: **foundation implemented; UI cutover pending.** The transport,
protocol, core workspace, pane worker process, server and client mirror are in
the tree with headless tests. The default UI still runs the v1 in-process
architecture. These documents remain the target contract.

| Document | Purpose | Status |
|---|---|---|
| [../ARCHITECTURE.md](../ARCHITECTURE.md) | target process/state architecture | draft for review |
| [CORE-PROTOCOL.md](CORE-PROTOCOL.md) | local core/client and core/worker wire contract | draft for review |
| [CONFIG.md](CONFIG.md) | session config vs client config vs session state | draft for review |
| [../adr/0015-process-architecture.md](../adr/0015-process-architecture.md) | decision record for the split | proposed |
| [../ROADMAP.md](../ROADMAP.md) | M6 milestones and parity gates | updated |

The v1 architecture is preserved in
[../archive/ARCHITECTURE-v1-in-process.md](../archive/ARCHITECTURE-v1-in-process.md).

## Review checklist

- [ ] Core reads only session/worker configuration; it never receives client
      fonts, opacity, padding, background images, keybindings or policy.
- [ ] Clients render session content with their own theme, fonts and policy.
- [ ] Application-set colors/cursor state are session state, distinct from
      client defaults and carried with an explicit "set" flag.
- [ ] One controller per session; observer and multi-client rules are defined
      in the first protocol version.
- [ ] Detaching a client does not kill panes; only a live-pane count of zero
      ends a session/core.
- [ ] A worker crash is reported as `crashed`, not silently as a detached
      session.
- [ ] Local-only stage 1 has no network listener and no remote auth story
      half-built.
- [ ] Protocol compatibility uses major.minor plus feature intersection;
      optional requests are feature-gated and unknown optional events are
      ignored rather than silently treating a server as newer.
- [ ] Every M6 milestone has a parity gate and a rollback point.
