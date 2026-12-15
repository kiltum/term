# Security model

Terminal output is attacker-controlled. Any process whose output reaches the
terminal — a `cat` of a downloaded file, an SSH session, a web page rendered by
a CLI — can emit escape sequences. The terminal must treat every byte as
untrusted input.

## Defaults

| Vector | Risk | Default policy |
|---|---|---|
| OSC 52 clipboard write | Exfiltration, clipboard poisoning | Ask, with payload size cap; configurable `ask`/`allow`/`deny` |
| OSC 52 clipboard read (`?`) | Silent exfiltration | **Deny**, not configurable in v1 |
| OSC 8 hyperlinks | Phishing via misleading display text | `http`/`https`/`mailto` only; sanitized, underlined, and opened only after a confirmation that shows the full URI |
| OSC 9 / 777 notifications | Spam, spoofed system notices | Rate-limited, sanitized, title prefixed with the client session label (`term`) and the sanitized application title |
| OSC 1337 / kitty / sixel graphics | Memory exhaustion, decompression bombs, local file reads | Dimension and byte caps; inline transfers only; file/shared-memory transfers refused; rejected images discarded; decode budget checked before decoding; sixel cannot reference files |
| OSC 50 font change | UI spoofing / font bugs | On by default; `font-osc50 = false` disables it. Accepts installed family names only and is rate-limited |
| OSC 7 cwd | Misleading shell integration | Display/fallback only; sanitized and capped. New panes inherit the kernel-reported cwd, then the sanitized OSC 7 path, then the configured session dir. Relative transfers use the kernel cwd, then the configured session dir, then a sanitized absolute OSC 7 path; local `file://localhost/...` URIs are normalized to paths, while other URIs and relative values are rejected as paths |
| DCS DECUDK | Keystroke injection | **Disabled** |
| PM (`ESC ^`) | Smuggling | Consumed and discarded |
| Paste | Accidental command execution | Bracketed paste; multiline/control-char paste warns; an oversized paste is truncated only after an explicit confirmation. The same `[paste]` policy applies to the GUI and TUI clients |
| URL opening | Command execution via unusual schemes | Scheme allowlist, sanitized URI, Command/Ctrl-click confirmation, backend re-check |
| Config | Code execution | TOML data only; no scripting in v1 |

## Sequence handling

- **Unknown sequences** are consumed and discarded; they must never be echoed
  back or rendered as text.
- **Length caps** apply to every string sequence, enforced in the tokenizer
  before the payload reaches a handler. Suggested caps: OSC 1 MiB, OSC 52
  100 KiB, DCS 1 MiB, APC 1 MiB.
- **C1 8-bit controls** are not interpreted in UTF-8 mode; they are invalid and
  ignored. This prevents sequence smuggling through mixed encodings.
- **Window operations** can resize the text area (DECCOLM with Allow80To132,
  `CSI 8/4 t`, maximize/fullscreen). Dimensions are clamped (1000 columns,
  500 rows) and the UI asks the window manager to match; a manager may refuse.
- **Responses** are only sent to the PTY, never to the screen, and are bounded.
  XTGETTCAP responses in particular must not reflect arbitrary input verbatim.
- **OSC 22 pointer shapes** accept a sanitized name and map through a fixed
  allowlist to a platform cursor; unknown names fall back to the default.
- **OSC 50 font changes** are enabled by default and can be disabled with
  `font-osc50 = false`. The name is sanitized, resolved only as an installed
  family, applied to the issuing pane, and rate-limited so output cannot make
  the UI scan font directories continuously.
- **OSC 52 queries** are denied in v1; a terminal has no safe way to distinguish
  a legitimate probe from exfiltration.
- **OSC 7501 program status** is untrusted input. Reports are capped per the
  specification (4096-byte sequence, 2048-byte decoded `msg`, 192-byte title,
  128-byte ids, 256 records with eviction) and a report that breaks a limit,
  has invalid base64 or contains a control character is discarded whole. Only
  the feature-detection reply is written back, and it never contains report
  data. `msg`/`title` are sanitized before display outside the grid and are
  never interpreted as markup or executed. Status updates never trigger audio,
  desktop notifications or external effects in phase 1; tab/picker markers are
  client-local.

## Hyperlinks

OSC 8 parameters and URIs are parsed, capped, sanitized and stored on affected
cells. Only `http`, `https` and `mailto` are accepted; `file:` and every other
scheme are dropped, so display text cannot smuggle a local-file or script URL
into the link table. URI and parameter bytes are capped (2 KiB each) and total
table bytes are bounded; control and bidirectional formatting characters are
stripped at ingest.

Link cells are underlined by the renderer. A platform-shortcut click
(Command-click on macOS, Ctrl-click elsewhere) resolves the link under the
pointer and shows the full URI in a confirmation dialog before calling the
system handler. On platforms where the shortcut is Ctrl, a mouse-aware
application keeps Ctrl-click and the terminal does not intercept it. Nothing
is auto-opened, and the platform backend re-checks the scheme. The link
reference survives reflow and copy.

## Images and graphics protocols

- Only inline data is accepted. kitty `t=f`, `t=t` and `t=s` file, temporary
  file and shared-memory transfers are refused with the same `EBADF` response,
  so terminal output cannot read local files through the graphics protocol.
- Sixel is decoded in the core into raw RGBA and cannot name a file or open a
  network connection; it is self-contained in the DCS payload. The tokenizer's
  1 MiB DCS cap bounds the wire data before the decoder allocates. A single
  sequence may process a bounded number of columns (including repeats and
  carriage returns), so `!Pn` amplification cannot make the decoder spin. The
  emitted buffer is rejected if it cannot fit the pending event byte budget, so
  a stream of full-size sequences cannot force repeated 32 MiB allocations
  ahead of the application draining events.
- Caps: 32 MiB per image, 64 MiB of stored kitty images, 16 Mi pixels and 16384
  pixels per side. Because sixel emits RGBA at four bytes per pixel, the 32 MiB
  per-image cap bounds it to 8 Mi pixels. The core rejects impossible
  dimensions before allocating; the UI shares one 32-placement and 64 Mi-pixel
  decoded budget across regular placements, virtual placements and retained
  animation roots, measuring compressed images from their own headers before
  decoding. Kitty store accounting charges each stored
  image and animation frame its payload bytes plus fixed per-image and
  per-frame metadata overhead against the 64 MiB budget, and caps the store at
  64 images and 1024 frames per image, so many tiny frames cannot bypass the
  byte cap. `U=1` virtual-placeholder placements clamp their display cell span
  to the inline-image pixel caps before an event is emitted, and the renderer
  draws an oversized virtual canvas one cell at a time from its source instead
  of allocating a full scaled copy.
- Color registers are bounded to 256 and persist across sequences until RIS or
  DECSTR; a malformed sequence does not commit its register definitions.
- The core reads only an image header for sizing, then hands the bytes to the
  application. `internal/clientui` enforces the same limits again before
  decoding.
- No network fetch; all image data is inline in the sequence.
- Decoded images are session-scoped and cleared on terminal reset and
  alternate-screen entry; resizing keeps them.
- Sixel raster attributes set the reported image extent; the Pan:Pad aspect
  ratio is ignored and pixels are square. Other OSC 1337 features remain out of
  scope.

## Paste

- Pasted text is wrapped in bracketed-paste markers when the application
  enables mode 2004.
- If the clipboard text contains newlines or C0 controls, the UI warns before
  sending; the check is configurable (`[paste] warn`) and on by default.
- The exact rule is implemented in `internal/policy.PasteNeedsWarning` and
  `PasteNeedsWarningBytes`: warn when the text contains LF, CR or any other C0
  control other than horizontal tab, plus DEL. Tabs and printable UTF-8 do not
  warn. Bracketed paste does not suppress the warning, because the unsafe
  bytes are still delivered to the application in one chunk.
- A clipboard larger than `[paste] max-bytes` (default 1 MiB, capped at
  256 MiB) is truncated only after a confirmation that says so; it is never
  silently shortened into a well-formed but corrupted paste. The TUI applies
  the same limit (and warns on the same control characters).
- An accepted large paste is split into PaneInput frames no larger than
  `input.MaxChunkSize`, including bracketed-paste markers. Each frame is
  enqueued all-or-nothing; when the worker's bounded PTY queue is full the
  worker waits for space instead of dropping a middle chunk, so the PTY sees
  one complete stream. A frame larger than the 4 MiB queue is rejected whole.
- Paste is never converted into key presses (no synthetic Enter).

## Notifications and title changes

- Titles (OSC 0/1/2) are sanitized: control characters stripped, length capped.
  `internal/policy.SanitizeText` strips C0/C1 controls, DEL and bidirectional
  controls (LRM, RLM, ALM, embeddings/overrides and isolates) and caps runes.
- Notifications are rate-limited per session and never include arbitrary
  actionable links. Bells and notifications use separate token buckets so one
  cannot starve the other. A visual bell is a local window flash; it carries
  no terminal data and follows the same rate limit as the audible bell.
- The macOS backend (`internal/platform`) shows notifications through
  `osascript`; the title is the client session label (`term`) plus the
  sanitized application title (for example `term — bash`), so a spoofed
  notification is identifiable. Text is passed as a separate argv value, never
  interpolated into the AppleScript source. Confirmation dialogs allow 4096
  runes so an OSC 8 URI (up to 2048 bytes) is shown in full.
- OSC 52 confirmation prompts use the same argv passthrough: the untrusted
  clipboard excerpt is never part of the script source. Encoded OSC 52 payloads
  over 100 KiB are dropped before decoding (about 75 KiB of decoded data)
  without prompting.

## Core/client IPC

Sessions live in a headless core and UI policy stays in clients. Design:
[ARCHITECTURE.md](ARCHITECTURE.md),
[design/CORE-PROTOCOL.md](design/CORE-PROTOCOL.md),
[adr/0015-process-architecture.md](adr/0015-process-architecture.md).

- The local core listens only on a Unix domain socket in a `0700` runtime
  directory, with socket mode `0600` and a same-UID peer-credential check. There
  is no network listener in stage 1.
- Worker channels are inherited socketpairs/pipes created at spawn, not
  discoverable sockets. Workers never read config files or open a listener.
- Control commands (create/close/split/shutdown/controller) are accepted only
  from authenticated clients. Terminal output can update pane state and request
  client effects but cannot invoke control commands.
- Every command that names a pane, tab or split node is also checked against
  the caller's attached session. Being a controller of one session never
  grants input, resize, close, topology or history access to another session.
  `PANE_SCROLL_REQUEST` requires an attachment; `POLICY_REPLY` must come from
  the controller that received the request; `SHUTDOWN` requires a controller.
  The one deliberate exception is the picker's `DELETE_SESSION` (feature
  `session-delete`): any same-UID client that negotiated the feature may
  force-remove a session, including one controlled elsewhere, so a wedged
  program can be killed without entering the session. This does not cross an
  OS boundary (pane programs run as the user and can signal processes), and
  terminal output can never invoke it. Every other command keeps the
  controller check.
- Client presentation configuration (fonts, opacity, padding, background,
  keybindings, clipboard policy) never crosses to the core. A remote client's
  config stays local; the core uses its own session config.
- Clipboard, notifications, URL opening and bell are client-side policy. A
  request with no attached controller is denied/cancelled with a timeout; a
  detached client must not leave a worker blocked forever.
- Per-pane worker processes provide crash and memory isolation, not a security
  sandbox. A compromised worker still has the user's shell permissions; OS
  sandboxing is a separate future decision.
- Frame lengths, strings, row counts, snapshots and policy payloads are bounded
  and fuzzed. One frame may be up to 36 MiB so a 32 MiB inline image fits; every
  other message is chunked. Unknown or oversized frames close the connection
  without reflection.
- Remote attach uses the user's own ssh over stdio
  (`ssh -T host term-headless __remote-proxy`). The proxy only forwards bytes
  to the remote core socket after the `TERM-REMOTE/1` marker. term adds no
  network listener and does not weaken `known_hosts`; authentication,
  encryption and host policy belong to OpenSSH. The local client trusts the
  remote core for the session it attaches to, so a compromised remote core can
  control that session's screen and input.

## Shell integration

- OSC 133 prompt/command markers are used for navigation and exit-code display
  only.
- Integration scripts are opt-in and installed explicitly; nothing is injected
  into the user's shell without consent.
- The terminal does not execute anything based on OSC 133 metadata.

## Local control plane and MCP

`term ctl` and `term mcp` are local clients over the same Unix socket. They
add no network listener and use the existing `0700` runtime directory, `0600`
socket and same-UID peer check.

Each GUI process also listens on a private `c<pid>.sock` for in-window attach
requests (ADR 0023). It uses the same private directory, `0600` mode and
same-UID peer check, accepts one bounded JSON request, and can only ask a
window to display a session the same user could already attach to. Terminal
output cannot reach this endpoint: a request comes from a process, not from
parsed bytes.

- A control client can create a session with its own command, cwd and
  environment (`CREATE_SESSION_EX`, feature `session-config`). That session is
  controlled by its creator; later tabs/splits inherit the resolved config.
- Input and resize are separate capabilities (ADR 0021). A control client may
  attach input-only to a shared session so it can type without taking the
  window's geometry; read-only observation remains available. Topology and
  resize require the resize capability. On an older core the one-controller
  rule applies and a UI-owned session is read-only.
- `term_screenshot` renders a pane's visible grid with the software renderer.
  It reads terminal state over the same local socket and does not require
  macOS screen-recording permission.
- The MCP adapter writes only to sessions it controls. Destructive tools
  (`term_close_session`) are named as such and are not retried automatically.
- MCP write/resize/close calls log the session, pane and byte/key counts to
  stderr; the text itself is never logged. Renaming logs the session id and
  name length only.
- Session titles, directories and previews are terminal state and may contain
  secrets. They are cached in memory by the core, bounded and sanitized, and
  never persisted. Renaming a session changes metadata only and cannot touch a
  pane. Text may still contain secrets, so
  captured scrollback is bounded but not redacted; agents must treat it as
  sensitive.
- No terminal output can invoke a control command or create/close a session.
  The MCP server never executes captured text.
- `term mcp` is stdio-only. Its stdout carries protocol JSON; logs go to
  stderr. Remote/HTTP MCP transports need pairing, authentication and an
  explicit ADR before they are added.
- `term ctl capture`/`term ctl wait` sanitize ESC/C1 and bidi formatting in
  plain output by default while keeping newlines and tabs; `--raw` restores the
  exact text for scripts. JSON output remains data and escapes controls.

## Remote attach over SSH

`term attach --ssh host` reaches a remote core through the user's OpenSSH
client. The local side runs `ssh -T` and tunnels TERM-IPC/1 over the child's
stdio to `term-headless __remote-proxy` (the full `term` binary also supports
the hidden mode). If the process has a controlling terminal, ssh may prompt
there for a password, one-time code or host-key confirmation; without one,
`term` adds `-o BatchMode=yes` so a missing credential fails instead of
hanging.

- SSH owns authentication, encryption, agent use and host-key verification.
  term never accepts passwords, never disables known_hosts checks and never
  adds a TCP or Unix listener for remote clients.
- The hidden proxy runs as the SSH user, starts that user's detached core if
  needed and connects to the `0600` Unix socket. Same-UID peer checks still
  apply; another user cannot attach through the proxy.
- Remote shell startup output is untrusted until the `TERM-REMOTE/1` marker is
  seen; it is discarded and never interpreted.
- Remote terminal output remains untrusted input to the local client. OSC 52,
  OSC 8, notifications and paste policy stay local; the remote core never
  receives local presentation config.
- Closing the SSH tunnel detaches the client; the remote core and its panes
  keep running. On a shared-session core a remote client may attach input-only
  to a session another client controls; an older core reports the controller
  conflict instead of taking the keyboard.
- The remote command is built as an argv and shell-quoted only for the remote
  shell; local strings are not passed through `sh -c`.
- The stdio startup scan is bounded in time and bytes, and a silent ssh is
  killed at the preamble deadline; the TERM-IPC handshake has its own timeout
  and a stalled SSH write is killed after five seconds. Remote ssh stderr shown
  in errors is sanitized before it reaches the local terminal.
- Session names are sanitized at creation and rename; titles, CWD and program
  status text are sanitized at listing/display time. OSC 7 paths are sanitized
  again after percent-decoding, so `%1b`/`%0a`/`%ff` cannot inject controls,
  invalid UTF-8 or bidi text into `term ls`, the picker or MCP output.

## Graceful core handoff

A takeover connection is accepted only from the same UID (the socket's peer
credential check), and it must be the first frame on a new connection. The old
core quiesces workers and passes their descriptors only to that process; a
same-UID process could already ptrace, signal or control the core, so this adds
no new boundary. Clients are told to reconnect and reattach; no terminal
content or presentation config crosses the handoff. A failed takeover resumes
the old core.

## File transfer

- Transfers run on their own core connection, attached with a transfer-only or
  input-capable mode; a read-only observer cannot transfer.
- Relative paths resolve inside the session root and cannot escape it: the
  active pane's kernel-reported working directory when available, then the
  configured/resolved session directory, then a sanitized absolute OSC 7 path.
  Absolute paths require the user to type them explicitly. Same-UID trust
  applies: this is not a sandbox against the user's own files.
- Terminal output can never start a transfer; only an explicit `term cp`, MCP
  call or UI action can.
- One regular file per transfer, bounded size; chunks are acknowledged, the
  final size and SHA-256 are verified, and the destination is replaced with an
  atomic rename after writing a private temporary file.
- Logs record direction, session, base name and size, never file contents.

## Runtime state

`$XDG_STATE_HOME/term/state.json` (or `~/.local/state/term/state.json`) holds
only the last working directory. It never contains window geometry,
environment variables, command lines, clipboard contents or shell history. The
directory is created `0700`, the file is written atomically with mode `0600`,
and malformed state is ignored. The saved directory comes from the shell
process's cwd when available, with an absolute OSC 7 path as fallback; neither
is used for privileged actions.

## Debug logging

- Debug logging (`TERM_DEBUG`) must never record clipboard contents or OSC 52
  payloads.
- Crash reports must not embed screen contents by default.

## Reporting

Security issues should go to the maintainers privately rather than a public
issue. A `SECURITY.md` contact will be added before the first release.
