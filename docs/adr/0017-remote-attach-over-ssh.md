# 0017. Remote attach over SSH stdio

- Status: accepted
- Date: 2026-11-18
- Supersedes: —

## Context

Sessions should survive a local UI only when the core is reachable. The next
step is reaching a core on another machine when the only available port is
SSH's (usually 22) and the remote machine already runs term (or a minimal
server binary).

Two different flows are possible:

1. **Remote TUI attach.** `ssh host`, then `term attach N` on the remote
   renders the session as a full-screen terminal UI to the SSH client. This is
   the tmux/screen model: no local changes, but the local UI degrades to an
   ANSI display and remote scrollback/images need their own handling.
2. **Local client, remote core.** The local Gio client renders the remote
   session with local fonts, theme, selection, search and policy. This requires
   a transport from the local client to the remote core.

Option 2 is the architecture's target: session state stays in the core and
clients own presentation. Implement it first. Keep option 1 documented as a
fallback for terminals where a local term is not available.

## Decision

Use the user's OpenSSH client as the transport for option 2.

- The local client spawns:
  `ssh -T -o BatchMode=yes host term-headless __remote-proxy`
- `term-headless __remote-proxy` is a hidden, presentation-free mode that
  ensures the remote per-user core is running, connects to its Unix socket,
  writes a fixed transport marker, and copies bytes between stdin/stdout and
  the socket. The full `term` binary provides the same mode for local testing.
  TERM-IPC/1 is unchanged end to end.
- The local side scans SSH stdout until the marker, discarding remote shell
  startup noise, and then hands the rest of the stream to
  `client.NewStream`. A failure includes a bounded tail of ssh stderr.
- Commands:
  `term attach --ssh user@host [session-id]`,
  `term --ssh user@host [session-id]`, and
  `term ls --ssh user@host`.
  Remote flags cover `-ssh-port`, `-ssh-arg`, `-ssh-env`, `-remote-term` and
  `-remote-config`.
- The session picker and HELLO-based listing work through the same connect
  function; a remote launch with several sessions shows the picker.
- SSH arguments are passed as an argv, never through a local shell. The remote
  command is shell-quoted for the remote shell. `BatchMode=yes` fails fast
  instead of asking for a password on a non-TTY.
- Only the client connection crosses SSH. The remote core still listens only
  on its `0600` Unix socket in a `0700` directory and checks same-UID peers.
  There is no TCP listener on either side, no `-L`/`-R` forwarding and no
  change to the sshd configuration.

`term-headless` (a pure-Go, CGO-disabled core/worker/proxy plus
`ls`/`ctl`/`mcp` binary) is the deployment target for machines that should not
install the Gio client. `make linux` cross-builds static binaries under
`bin/linux-<arch>/` that need no Go toolchain or desktop libraries on the
server. The local `term` binary also provides the hidden proxy mode for
developer testing.

## Security

- Authentication, encryption and host-key verification are OpenSSH's
  responsibility. term does not weaken known_hosts checks and does not handle
  passwords.
- The proxy runs as the SSH user and connects to that user's core socket; the
  existing peer-credential check still applies. Another user cannot reach this
  core through the proxy.
- A remote shell's startup output is untrusted bytes before the marker; it is
  discarded and never interpreted.
- Remote terminal output remains untrusted local-client input. OSC 52, OSC 8,
  notifications and paste follow the local client's policy.
- The proxy starts a detached core when needed; closing SSH does not kill a
  session.

## Consequences

Benefits:

- full local rendering and policy for a remote session;
- only port 22 is needed and no sshd forwarding is required;
- no protocol change; the same client/core/worker code paths;
- clear failure modes (BatchMode host-key/password errors, bounded stderr);
- the proxy and core are pure Go and suitable for a headless server install.

Costs and follow-ups:

- non-interactive SSH auth is required (keys/agent plus a known host key);
- each window opens its own ssh connection until multiplexing/ControlMaster
  reuse is added;
- the UI event loop currently writes to the transport synchronously; a bounded
  asynchronous writer is needed before high-latency/high-output use is
  comfortable;
- image and scrollback traffic over slow links need coalescing/compression;
- observer/takeover rules for a remote session already controlled by a remote
  UI are still basic (controller conflicts are reported);
- remote TUI attach remains the planned fallback for environments without a
  local term client.

## Alternatives considered

- **TUI attach only.** Feasible and universal, but loses the client-owned
  presentation benefits for remote sessions. Keep as fallback, not the primary
  remote path.
- **TCP listener on the core.** Rejected: new authentication, exposure and
  firewall surface; SSH already provides the required transport.
- **SSH port forwarding (`-L`/`-R`).** Rejected as the default: depends on
  forwarding being allowed, adds path/quoting complexity, and stdio is simpler
  for one client connection. Forwarding can still be a manual workaround.
- **Native `x/crypto/ssh` transport.** Rejected for the first cut: it would
  require reimplementing ssh_config, agent, known_hosts and ProxyJump UX. It may
  return later for multiplexing or Windows.
- **Binary TERM-IPC smuggled through a PTY escape channel.** Rejected: fragile
  line-discipline handling, high overhead and an untrusted-output trigger.

## Amendment 2026-11-18: interactive authentication

`BatchMode=yes` is now added only when the process has no controlling
terminal. With a terminal available, ssh may prompt for a password, one-time
code or host-key confirmation; ssh writes those prompts to `/dev/tty`, so the
TERM-IPC stream on stdout is unaffected. Without a terminal the old fail-fast
behavior stays and the error says why. Scripts that want the old strictness
pass `--ssh-arg=-o --ssh-arg=BatchMode=yes`. `-J` (ProxyJump) is a first-class
flag on `term ls`/`attach`/`rename`; ssh flags must precede `--ssh` because
`--ssh` consumes its host argument.

The non-interactive path never modifies the ssh child's environment: ssh may
forward `LC_*`/`LANG` to the remote session (`SendEnv`/`AcceptEnv` is common
in distro configs), so changing it locally would rewrite the remote shell's
locale. Failure classification uses ssh's exit status instead of matching
error text: ssh exits 255 for its own failures (auth, connection, host key)
and passes the remote command's status through otherwise (127 for a missing
binary). A "no terminal for prompts" hint is appended only for the
non-interactive case.

## Amendment 2026-12-05: resolving the remote launcher

A bare remote launcher name is now resolved by a small `/bin/sh` wrapper: it
checks the login shell's `PATH`, and if the executable is absent, prepends
`$HOME/.local/bin`, `$HOME/bin`, `/usr/local/bin`, `/opt/homebrew/bin`,
`/usr/bin` and `/bin` before `exec`. This matters because `term install-cli`
falls back to `~/.local/bin`, while a non-interactive ssh shell often has a
PATH without it. The wrapper is passed as one double-quoted argument to
`/bin/sh -c`, so the remote login shell does not need to understand the script
syntax. An explicit `--remote-term` path is executed directly. SSH arguments
are still passed as argv; the remote command is still shell-quoted.
