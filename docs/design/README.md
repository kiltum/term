# M6 design documents

Status: **foundation and first Gio client implemented.** The default `term`
launch now uses the core/worker/client path. The first client supports attach,
detach/reattach, tabs/splits, rendering, input, resize, scrollback fetching,
bell/title and font zoom; selection/copy, mouse reporting, search, clipboard
policy, notifications, images and reload are the next parity slice. The first
client also has selection/copy, bracketed paste, mouse reporting, scrollback
search, background images, OSC 8 links, OSC 22/50 and local OSC 52/notification
policy. Multiple client windows live in one UI process and attach to free
sessions or create new ones; `term ls` / `term attach <id>` select a session
from the CLI. The v1 in-process window has been removed. The M7 control plane
foundation is also live: `internal/control`, `term ctl` and the stdio `term mcp`
adapter create, drive, capture and wait on sessions (ADR 0016). Remaining
client gaps are inline images/sixel, synchronized-output batching, live config
reload, a session picker and tab-strip overflow.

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
