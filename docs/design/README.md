# M6 design documents

Status: **core/worker/client path is the default and feature parity is complete
except image replay.** The client covers attach/detach, tabs/splits, rendering,
input, resize, scrollback, selection/copy, paste, mouse, search, links, OSC
22/50, notification/OSC 52 policy, background and inline images (iTerm2, kitty,
sixel, animation and placeholders), synchronized output, live presentation
reload and a multiple-session picker. Multiple windows live in one UI process.
The M7 control plane is live through `internal/control`, `term ctl` and the
stdio `term mcp` adapter (ADR 0016). Remote attach over an SSH stdio tunnel is
implemented (ADR 0017); the TUI fallback and transport hardening remain.
Remaining client work is replaying image placements to a client that attaches
after they were created.

| Document | Purpose | Status |
|---|---|---|
| [../ARCHITECTURE.md](../ARCHITECTURE.md) | target process/state architecture | draft for review |
| [CORE-PROTOCOL.md](CORE-PROTOCOL.md) | local core/client and core/worker wire contract | draft for review |
| [CONFIG.md](CONFIG.md) | session config vs client config vs session state | draft for review |
| [../adr/0015-process-architecture.md](../adr/0015-process-architecture.md) | decision record for the split | proposed |
| [../adr/0018-program-status-and-attention.md](../adr/0018-program-status-and-attention.md) | OSC 7501 program status and the visual bell | accepted |
| [../adr/0019-force-session-delete.md](../adr/0019-force-session-delete.md) | force-delete a session from the picker | accepted |
| [../ROADMAP.md](../ROADMAP.md) | M6 milestones and parity gates | updated |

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
