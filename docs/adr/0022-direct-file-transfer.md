# 0022. Direct file transfer over TERM-IPC

- Status: accepted (v1 core, `term cp` and MCP tools implemented; the UI
  drag-and-drop target follows once the pinned Gio version exposes file-drop
  events, and a progress panel follows with it)
- Date: 2026-11-23
- Supersedes: —
- See also: [0014](0014-remote-file-transfer.md) (TXF/1 for the terminal-stream case), [0017](0017-remote-attach-over-ssh.md)

## Context

A user who reached a host with `term attach --ssh host` (or `-J jump`) already
has an authenticated, end-to-end SSH path to a machine running `term-headless`.
They expect `term` to move a file over that path without a separate `scp`/`sftp`
setup, credentials or host resolution.

ADR 0014 designed TXF/1 for a different situation: the session ends inside
tmux/screen on a host where `term` is not installed, so the transfer must travel
through the terminal byte stream via a pasted Python helper. That design stays
for that case, but it is the wrong tool when both ends are `term`: it needs a
user-armed paste, is text-safe rather than efficient, and goes through the
multiplexer's flow control.

The existing transport carries one session per connection and one framed stream.
Large payloads (images up to 32 MB, future transfers) sharing that stream would
head-of-line-block keystrokes and echo on slow links.

## Decision

Implement **direct file transfer** as a TERM-IPC feature (`file-transfer` v1)
between a client and a core, exposed through the same SSH target resolution as
attach.

### Transport

- The transfer uses its **own core connection**, not the session's stream: a
  local Unix socket connection, or a second SSH channel/connection opened with
  the same target/args as attach. ControlMaster reuse makes that cheap.
- This keeps interactive traffic and bulk data independent: no head-of-line
  blocking, and a transfer can outlive the window that started it.
- Chunks are bounded (64 KiB) with credit-based flow control; a slow disk or
  link never causes unbounded buffering in the core or client.

### Core-mediated paths

- The core serves the transfer because it already runs as the user, owns
  sessions and knows the session's last reported working directory. Workers
  keep parsing terminal output and do no file I/O.
- A transfer connection attaches to a session with the `transfer` capability
  (implied by `input` or explicitly granted). Relative paths resolve against
  the session's last reported cwd; absolute paths require an explicit flag and
  a confirmation in the UI. Paths are cleaned and must not escape through
  `..` or NUL bytes.
- One file per request first; directories and resumption are later features.
  Metadata: size, mode, SHA-256. Downloads write to a temporary file in the
  destination directory and rename atomically; uploads validate size and hash
  before the final rename.
- Terminal output can never start a transfer. Only an explicit client command
  (CLI, drag and drop, MCP tool) can.

### UX

- `term cp --ssh host ./build.log :/tmp/` and `term cp --ssh host :logs/app.log .`
  reuse `--ssh`, `-J`, `--ssh-arg`, config and environment resolution. A bare
  `:` means the session cwd.
- Drag and drop onto a window uploads to that session's cwd; a window menu
  downloads.
- MCP: `term_upload`/`term_download`, scoped to the session cwd unless
  explicitly allowed, with the same "captured output is data" rules.
- Progress and cancel are shown per transfer; errors name the path and reason.

### Security

- Same UID as the core; remote access is SSH-authenticated as today. Transfers
  add no new network listener and no new privilege.
- The destination/source root is the session cwd by default. Absolute paths
  and overwrite require an explicit flag/confirmation.
- Transfer metadata is logged (name, size, direction, session); file contents
  are not.

## Consequences

Easier:

- `term cp --ssh` works wherever attach works, including jump hosts, with no
  extra credentials or daemons;
- bulk data cannot stall typing, echo or images;
- the same feature works locally (two windows, agent uploads).

Harder:

- a second connection/channel and credit protocol to implement and test;
- path policy and overwrite behavior need user-facing decisions;
- two transfer designs must be documented clearly: direct (this ADR) and TXF/1
  (ADR 0014) for sessions that end inside tmux/screen without `term`.

Giving up: resumption, multi-file/directory transfers and transfer over a
plain tmux session in v1; those stay with TXF/1 or a later version.

## Alternatives considered

- **Reuse TXF/1 whenever both ends run term.** Rejected: slower, text-only
  carriers, a pasted helper, and no separation from interactive traffic.
- **Send transfer frames inline on the session connection.** Rejected: head-of-
  line blocking and a transfer would die with the window.
- **Do the I/O in the worker.** Rejected: widens the process that parses
  untrusted output with filesystem writes for no benefit.
- **Require `scp`/`rsync` with the same SSH config.** Rejected: fails behind
  jump hosts and inside a session where the user's local ssh config is not the
  same environment; the point is to use the path already established.
