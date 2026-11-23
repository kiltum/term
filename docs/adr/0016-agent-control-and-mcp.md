# 0016. Agent control plane and MCP adapter

- Status: accepted
- Date: 2026-11-17
- Supersedes: —

## Context

The M6 core already owns sessions, panes and PTYs and exposes them over
TERM-IPC/1. A UI client attaches and controls a session, but there is no
supported way for a script, test or local agent to:

- list sessions and panes;
- create a headless session with its own command, cwd and environment;
- type into a pane and read its screen or scrollback without a Gio window;
- wait for output instead of polling;
- close a session it created.

Two needs drive this now. First, agents (including coding assistants) can use
a persistent terminal as a workspace across turns. Second, the project's own
integration tests need to drive the real core/worker path without AppleScript,
accessibility permissions or a visible window. The roadmap already lists a
local control CLI and a control plane as M7 work.

MCP (Model Context Protocol) is the standard way a local agent asks a tool for
capabilities. A terminal MCP server is therefore a natural second front end
onto the same control plane — not a replacement for the core or the UI.

## Decision

Add a headless control client, a CLI and an MCP adapter:

1. **`internal/control`** — a pure-Go TERM-IPC/1 client with no Gio dependency.
   It owns one connection per session, mirrors pane state with
   `internal/client.Mirror`, and exposes list, create, attach (controller or
   observer), send text/keys, capture (visible + scrollback), screenshot
   (software-rendered PNG of the visible grid, no display permission), wait,
   resize,
   close and detach.
2. **`term ctl`** — a CLI over the same package:
   `ls`, `new`, `panes`, `send`, `keys`, `capture`, `wait`, `resize`, `close`.
   A command-created session persists after the CLI exits, exactly like a UI
   window closing.
3. **`term mcp`** — an stdio MCP server over `internal/control`, built on the
   official Go MCP SDK. Tools: list sessions/panes, create, send, capture,
   screenshot,
   wait, resize, close, rename, observe and detach. Listing includes the
   session-metadata title and directory when the core supports them. It is a
   thin adapter; no terminal parsing or policy lives in it.
4. **Protocol addition** — `CREATE_SESSION_EX` (`session-config` feature) lets
   a client override the worker config for one session: executable/argv,
   environment, cwd and scrollback. Empty fields inherit the core's configured
   session, and later tabs/splits in that session reuse the resolved config.
   The baseline `CREATE_SESSION` is unchanged; the core advertises
   `session-config` and `observer-client`.
5. **Ownership and safety** — a session created through the control plane is
   controlled by its creator. The MCP adapter writes to sessions it controls;
   on a shared-session core it may also attach input-only to a UI-owned
   session, so a UI and an agent can both type. Superseded in part by
   [0021](0021-shared-sessions.md); resize/geometry ownership remains single.

## Security

The control plane is local and same-user: Unix socket in a `0700` runtime
directory, `0600` socket, peer-credential check, no network listener. It does
not weaken the terminal-output rule: output can change pane state and request
client effects, but can never create, close or control another session.

An agent that can type into a pane can execute commands as the user. The
mitigations are scoping and explicitness, not a sandbox:

- default to sessions created by the adapter;
- observer attach for anything a UI controls, and no write through it;
- destructive tools (`term_close_session`, pane close) are named as such;
- MCP write/resize/close calls log session, pane and byte/key counts to stderr
  (never the text itself);
- API keys and similar secrets can appear in captured scrollback; capture is
  bounded but not redacted. Agents should treat captured text as sensitive.
- `term mcp` has no TCP listener and does not read terminal output as commands.

## Consequences

Benefits:

- agents and tests use the real core/worker path without the GUI;
- a persistent terminal workspace between turns;
- one control implementation serves CLI, MCP and future automation;
- no new session ownership inside clients; the core stays the authority;
- protocol negotiation keeps old cores usable: a core without `session-config`
  gets the baseline create path.

Costs and limits:

- `CREATE_SESSION_EX` is a new optional message and must stay versioned;
- a control connection holds a controller slot; an agent-created session is
  free when the MCP server exits, so another client may then attach;
- scrollback capture fetches pages and has bounded timeouts;
- the MCP server logs to stderr and writes protocol JSON only to stdout;
- observer writes, controller promotion and multi-agent arbitration remain
  future work.

## Alternatives considered

- **MCP inside the core.** Rejected: the core is a per-user singleton with no
  agent lifecycle, JSON-RPC or SDK dependency; MCP servers are per-agent and
  must remain replaceable adapters.
- **UI-only automation (AppleScript/accessibility).** Rejected for tests:
  flaky, macOS-only and cannot reliably target background windows. Kept only
  as a manual smoke path.
- **A shell wrapper around the PTY.** Rejected: it would bypass the core,
  duplicate session ownership and lose pane state, scrollback and protocol
  tests.
- **Network MCP/HTTP transport.** Rejected for now: same-user local socket is
  the existing trust boundary. Remote access needs pairing, authentication and
  authorization first.
- **Reusing `-e`/ephemeral cores for every agent session.** Rejected: a shared
  per-user core with per-session config is simpler and keeps sessions
  discoverable through one `term ls`.

## Follow-up documents

- [../ARCHITECTURE.md](../ARCHITECTURE.md) — control plane in the process model.
- [../design/CORE-PROTOCOL.md](../design/CORE-PROTOCOL.md) — `CREATE_SESSION_EX`
  and feature registry.
- [../SECURITY.md](../SECURITY.md) — local control/MCP boundaries.
- [../ROADMAP.md](../ROADMAP.md) — M7 control-plane items.
