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
Shared sessions (ADR 0021), graceful core handoff (ADR 0020), direct file
transfer (ADR 0022) and in-window attach (ADR 0023) are implemented. Remaining
client work is replaying image placements to a client that attaches after they
were created, a UI drag-and-drop transfer target, and optional presentation
defaults for thin clients.

| Document | Purpose | Status |
|---|---|---|
| [../ARCHITECTURE.md](../ARCHITECTURE.md) | target process/state architecture | draft for review |
| [CORE-PROTOCOL.md](CORE-PROTOCOL.md) | local core/client and core/worker wire contract | draft for review |
| [CONFIG.md](CONFIG.md) | session config vs client config vs session state | draft for review |
| [../adr/0015-process-architecture.md](../adr/0015-process-architecture.md) | decision record for the split | proposed |
| [../adr/0018-program-status-and-attention.md](../adr/0018-program-status-and-attention.md) | OSC 7501 program status and the visual bell | accepted |
| [../adr/0019-force-session-delete.md](../adr/0019-force-session-delete.md) | force-delete a session from the picker | accepted |
| [../adr/0020-graceful-core-handoff.md](../adr/0020-graceful-core-handoff.md) | update the core without ending sessions | accepted |
| [../adr/0021-shared-sessions.md](../adr/0021-shared-sessions.md) | multiple input clients, capabilities, per-client view | accepted |
| [../adr/0022-direct-file-transfer.md](../adr/0022-direct-file-transfer.md) | `term cp`/MCP transfer over the attach path | accepted |
| [../adr/0023-in-window-attach.md](../adr/0023-in-window-attach.md) | in-window `term attach` and `--destroy` | accepted |
| [../ROADMAP.md](../ROADMAP.md) | M6 milestones and parity gates | updated |

## Review checklist

- [ ] Core reads only session/worker configuration; it never receives client
      fonts, opacity, padding, background images, keybindings or policy.
- [ ] Clients render session content with their own theme, fonts and policy.
- [ ] Application-set colors/cursor state are session state, distinct from
      client defaults and carried with an explicit "set" flag.
- [x] Input and resize are separate capabilities; multiple input clients are
      allowed and one geometry policy (smallest interactive grid) is defined.
- [ ] Handoff preserves session ids, worker PTYs and program state; a failed
      takeover resumes the old core.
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
