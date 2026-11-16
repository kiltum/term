# 0014. Remote file transfer over the terminal stream (TXF/1)

- Status: proposed
- Date: 2026-11-16
- Supersedes: —

## Context

The author's normal access path is: local machine → SSH to a bastion → attach to
tmux/screen → SSH to the final host. A file on the final host cannot be reached
with a local `scp`/`rsync`, because the final host is behind the bastion and the
session lives inside a multiplexer. Today the workaround is copy-pasting output
through the terminal or making several manual `scp` runs.

Constraints established during planning:

- Hosts are Linux/macOS, under the author's control, protected by IAM, DPI and
  antivirus, with no internet access and no package installs. Python 3 is
  present everywhere; `base64`, `gzip`, `openssl` and the usual coreutils are
  commonly present.
- Files are usually a few KB, up to about 100 MB. Logs are the common payload
  and compress well. Transfers are often time-sensitive, so speed is preferred
  over app-level cryptography.
- The transport is already SSH (per hop). There is no requirement for PGP,
  application-level encryption or signing.
- tmux and screen settings and versions are not under the author's control.
  A resize or pane switch during a transfer may be disallowed; a clean failure
  is acceptable. Resumption is not required.
- Terminal output is generally untrusted. A transfer must not be triggerable by
  ordinary output; the user must explicitly arm each transfer.

Prior art and why it does not fit directly:

- **zmodem (lrzsz)** is binary, needs `rz`/`sz` on both ends, and multiplexers
  break its flow control.
- **trzsz** has the right wire ideas (text-safe chunks, checksums, progress) but
  needs a `trz`/`tsz` binary on both ends, which cannot be installed here.
- **kitty `kitten transfer`** implements a transfer protocol over the tty and
  supports tmux passthrough, but the remote side still needs the kitten
  (a kitty Python package). Only its design is reusable.
- **OSC 1337 `File=…;inline=0`** can download a file, but it is an iTerm2 image
  namespace, has no checksum/ack/negotiation, and its pass-through is not
  guaranteed.
- **OSC 52** is clipboard policy with a 100 KiB cap, not a transport.

## Decision

Implement **TXF/1**, a small, user-armed file-transfer protocol over the
terminal byte stream, with a single embedded Python 3 helper for the remote
side and a native implementation in `term` for the local side.

Scope: one file per transfer, one active transfer per pane, both directions.
Out of scope: resumption, multiple files/directories per transfer, encryption,
OS notifications, and any remote-side install.

### User flow — receive (remote → local, implemented first)

1. The user triggers the `receive-file` action. The terminal:
   - generates a random 16-byte token (32 hex chars),
   - arms the focused pane for a receive transfer,
   - puts a ready-to-paste `python3 -c '…' send …` command carrying the token on
     the clipboard,
   - starts a 120-second arming timeout.
2. The user pastes the command into the pane and presses Enter. Normal input is
   still allowed until the transfer becomes active, so pasting works.
3. The helper disables tty echo, then announces `begin` with host, file name,
   plaintext size, compression and SHA-256.
4. The terminal validates the token, caps and metadata, resolves the destination
   and replies with `go` (including the carrier attempt number).
5. The helper streams compressed chunks. The terminal decompresses and hashes
   incrementally into a temporary file in the destination directory.
6. On `end`, the terminal verifies the plaintext size and SHA-256. On success it
   atomically renames the temporary file over the target and replies `ok`; on
   any failure it removes the temporary file, replies `err`, and shows the
   reason.
7. The bottom-line overlay reports progress and the final path/size for about
   four seconds. No save dialog and no OS notification.

### User flow — send (local → remote)

1. The user triggers `send-file`, picks a local file, and the terminal:
   - generates the token and destination default `./<basename>`,
   - arms for a send transfer,
   - puts a `python3 -c '…' recv --dest ./<basename> …` command on the
     clipboard. The user may edit the pasted command, including the destination.
2. The user pastes and runs it. The helper prints `ready` (after disabling echo)
   through its carrier attempts.
3. The terminal accepts the token-matching `ready`, replies `start`, and begins
   sending `begin`/`data`/`end` as shell-safe text input lines.
4. The helper writes to a temporary file next to the destination, verifies size
   and SHA-256, atomically renames over the target, and reports `ok` or `err`
   through the negotiated carrier.
5. The terminal stops on `ok`/`err`, on a missing acknowledgment past the
   timeout, on Esc, or on a resize, and restores input.

Upload payload is always sent as text input lines; only the helper's
`ready`/`ack`/`ok`/`err` output needs a carrier that survives the multiplexer.

### Carrier negotiation

The terminal cannot tell whether tmux or screen is upstream, and the helper runs
on the final host, where `$TMUX` is normally not present. Negotiate instead of
guessing.

- The helper emits `begin` (receive) or `ready` (send) with a `try=1` field over
  **plain OSC** first.
- If no `go`/`start` arrives within about 1.5 seconds, it repeats the frame with
  `try=2`, wrapped in tmux DCS passthrough so `allow-passthrough on` forwards it
  verbatim.
- If that also gets no reply, it repeats with `try=3` as **plain text lines**.
- The terminal echoes the accepted `try` value in `go`/`start`, so a late reply
  to an earlier attempt cannot select the wrong carrier. Repeated `begin`/
  `ready` frames for the same id are idempotent; the terminal re-sends its
  reply.
- `carrier = "osc" | "text"` disables the ladder; `auto` (default) uses it.
- If no attempt is answered, the helper prints one explanatory line naming the
  `--carrier` override and exits non-zero; the terminal disarms on timeout.

The exact tmux passthrough spelling must be confirmed by the M0 probe. The
expected form is `ESC P tmux; <sequence with ESC doubled> ESC \`, with the inner
OSC terminated by BEL.

### Carriers

**Carrier A — OSC.** `ESC ] <code> ; <payload> BEL` (or `ST`). The code is a
dedicated private OSC number, chosen during implementation and recorded in
`docs/PROTOCOL.md`; it must not collide with 1337, 5113/5522-style kitty
numbers, 133, 99/777, or the color/clipboard range. Working name: **OSC 5510**.
Chunks are up to 16 KiB of base64, lowered if the probe shows a multiplexer
limit.

**Carrier B — text.** `": " <payload> "\n"`. Every line starts with the POSIX
no-op builtin `:`, so a line that lands at a shell prompt (receiver death, pane
switch) executes nothing. The payload alphabet is restricted to
`[A-Za-z0-9 ._+/=-]`: no `;`, `&`, `|`, `$`, quotes, `!`, `#`, globs or
backticks, because those are shell metacharacters. Chunks are at most 3000
base64 characters to stay under the canonical tty line limit.

Text-carrier capture must tolerate escape sequences inserted by tmux at grid-row
boundaries: while capturing a transfer line, skip CSI/OSC/ESC sequences, accept
only base64 characters and whitespace, and abort on any other printable text
(interference). Captured lines are not drawn. Lines with a mismatched token or
malformed grammar are printed normally.

### Wire protocol

All frames are ASCII, single-space separated, `key=value` fields. Values use
`[A-Za-z0-9._+/=-]`; base64 fields use the standard alphabet. Every frame
carries the transfer id and token; frames with another token or id are ignored.

```
begin <id> <token> try=<1|2|3> v=1 host=<name> name=<b64> size=<n> \
      comp=<gzip|none> sum=<sha256hex> maxchunk=<n>
data  <id> <token> seq=<n> <base64>
end   <id> <token> chunks=<n> sum=<sha256hex>
ready <id> <token> try=<1|2|3> maxchunk=<n>
ack   <id> <token> next=<n>
ok    <id> <token>
err   <id> <token> reason=<token>
abort <id> <token>
go    <id> <token> try=<n>        # terminal → helper
start <id> <token> try=<n>        # terminal → helper
```

- **Directions.** Remote → terminal output uses carrier A or B. Terminal →
  remote control is always a Carrier-B text line, because input is typed bytes;
  those lines are also `: `-prefixed and therefore shell no-ops.
- **Direction gating.** In receive mode the terminal accepts
  `begin`/`data`/`end`; in send mode it accepts `ready`/`ack`/`ok`/`err`.
  Everything else is ignored. This protects against tty echo and stray
  loopback.
- **Token.** 16 random bytes, hex-encoded. It is an anti-accident and
  anti-stale-transfer measure, not an authentication boundary.
- **Sequence.** `seq` starts at 1 and increases by one per `data` frame.
  `ack next=<n>` is cumulative: all frames below `next` are safely received.
- **Plaintext metadata.** `size` and `sum` describe the decompressed content;
  the terminal checks both before the final rename.
- **Compression.** `comp=gzip` unless the sender detects an already-compressed
  payload by magic (gzip, zip, png, jpeg, gif, webp, xz, zstd, 7z). Default gzip
  level is 1 for speed; configurable 1–9.
- **Chunking.** OSC: at most 16 KiB base64 per frame. Text: at most 3000 base64
  characters per line and never above the receiver's `maxchunk`.
- **Flow control.** The sender keeps at most `window` (default 128 KiB) of
  base64 unacknowledged. The receiver acks at least every half-window. Download
  gets end-to-end backpressure from the pty/TCP path but still sends periodic
  acks for progress and abort detection.
- **Timeouts.** No frame for 15 seconds aborts the transfer. Arming without a
  first frame for 120 seconds disarms. A pane or window resize aborts
  immediately.
- **Errors.** `reason` is one of `bad-frame`, `bad-token`, `disk-full`,
  `size-mismatch`, `hash-mismatch`, `timeout`, `aborted`,
  `unsupported-carrier`, `internal`. The terminal shows the reason in the
  overlay and removes the temporary file.

### Helper

One embedded Python 3 file, standard library only, no temporary files on the
remote beyond the destination temporary file. Actions:

```
send <path> [--token T] [--carrier auto|osc|text] [--maxchunk N]
recv --dest <path> [--token T] [--carrier auto|osc|text] [--maxchunk N]
```

Delivery is a single pasted line, e.g.:

```
python3 -c 'import base64,zlib;exec(zlib.decompress(base64.b64decode("…")))' send --token txf1-<hex> /var/log/app.log
```

The terminal embeds the compressed helper and generates the line, including the
token and arguments. A leading space is included so shells configured with
`HISTCONTROL=ignorespace`/`HIST_IGNORE_SPACE` do not record it.

Helper requirements:

- Disable tty echo (`termios`) before printing `ready`/`begin`; restore it in
  `finally` and on SIGINT/SIGTERM. A SIGKILL can leave echo off; the README/docs
  note `stty sane` as the recovery.
- Read control lines from stdin non-blockingly while sending, so `abort` and
  `ack` are handled during a download.
- Print nothing on success; report failures through `err` frames (or one plain
  line when no transfer was established at all).
- Include `v=1`; the terminal rejects a helper whose version does not match the
  terminal's, with “copy the command again”.
- Refuse to run without a tty on stdin.

### Destination, naming and overwrite

- Incoming root: `[transfer] directory` (default `~/Downloads`), but paths are
  resolved at startup/reload and `~`/relative handling follows the existing
  config-path rules.
- Layout: `<directory>/<host>/<basename>`. `host` comes from the helper
  (`socket.gethostname()`), is sanitized to `[A-Za-z0-9._-]{1,64}`, and becomes
  `unknown-host` if unusable.
- `name` is base64 on the wire. The terminal decodes it, takes the basename,
  strips C0/C1 and bidirectional controls, rejects empty names, and caps the
  result at 255 bytes.
- Host directories are created `0755`; files are written with the user's umask
  (typically `0644`). The temporary file is created in the destination
  directory, then renamed atomically. `overwrite = true` replaces an existing
  target; `false` fails with `err` and leaves the target untouched.
- Upload destination defaults to `./<basename>` in the remote current
  directory. The helper writes `<dest>.txfx-tmp-<rand>`, verifies, then renames
  over `<dest>`.

### UI

- Bottom-line overlay in the owning pane, drawn as chrome (not part of the grid;
  no PTY resize, no `vt` state, no scrollback impact), using the tab-bar
  font/colors:
  `↓ app.log  42%  3.1 MB/s  12.4/29.6 MB  ·  Esc cancel`.
  Completion/failure remains about four seconds:
  `✓ Saved ~/Downloads/host/app.log (12.4 MB)` or
  `✗ Transfer failed: hash mismatch — nothing saved`.
- Panes with fewer than three rows fall back to a tab-title indicator.
- Progress updates are throttled to about 10 Hz.
- **Input quarantine** begins when a token-matching transfer becomes active,
  not when the user arms: keyboard, IME, paste and mouse-reporting input are
  dropped for that pane until completion. `Esc` cancels; window close/quit and
  tab/pane operations remain available and abort the transfer. Dropped input is
  never replayed.
- No save/open dialogs for incoming files, no OS notifications. Upload opens a
  native file picker.
- Actions added to `internal/keybind`: `receive-file`, `send-file`. Proposed
  defaults (rebindable): `receive-file = "cmd+shift+r"`, `send-file =
  "cmd+shift+s"`.

### Architecture placement

| Piece | Location | Notes |
|---|---|---|
| Frame grammar, chunker, ack window, state machine, sanitization hooks | new `internal/transfer` | Pure; unit- and fuzz-tested; no I/O or clocks. |
| OSC frame recognition, token gate, text-line capture/suppression | `vt` | Pure. Emits a bounded `EventTransfer`; no decode, no I/O, no timeouts. Follows the OSC 52 pattern of passing raw base64 to the UI. |
| Decompression, SHA-256, temp file, rename, progress, timeouts, quarantine | `internal/ui` | Work happens off the session lock; the event queue aborts (never drops) on overflow. |
| Decisions: caps, confirmation-free auto-save, name sanitization | `internal/policy` | Same pattern as paste/OSC 52. |
| File picker, clipboard | `internal/platform` | NSOpenPanel glue plus the existing clipboard. |
| Embedded helper, bootstrap and command generation | `cmd/term` + `internal/transfer` | `go:embed`; also usable by tests. |
| `[transfer]` config | `internal/config` | Defaults, validation, `Dump`, dump→parse test. |

`vt` must not block inside `Screen.Write` waiting for UI space. Transfer events
are bounded, and a full event queue aborts the transfer with a clear error.

### Configuration

```toml
[transfer]
directory = "~/Downloads"   # incoming root; layout is <directory>/<host>/<file>
max-bytes = 268435456       # per file, wire and decompressed
timeout = "15s"             # no-progress abort
window = 131072             # unacknowledged base64 bytes for upload
carrier = "auto"            # auto | osc | text
compress = "auto"           # auto | gzip | none
compress-level = 1          # 1..9; speed-first default
overwrite = true
```

Validation ranges: `max-bytes` 64 KiB–4 GiB; `timeout` 1 s–10 min; `window`
16 KiB–4 MiB; `compress-level` 1–9. Every option needs a default, a validation
rule, a commented line in `config.Dump`, and a dump→parse round-trip test.

### Security posture

This is a single-tenant, IAM-protected environment reached over SSH; the goal is
correctness and accident prevention, not defense against hostile tenants.

- No application-level encryption or signing. Each hop is already SSH; the
  terminal adds integrity, not confidentiality.
- The token prevents ordinary output, stale helpers, and transfers armed for a
  different pane/window from being accepted. It is not an authentication
  boundary.
- Arming a transfer is the authorization. Unarmed protocol-looking output is
  inert (OSC ignored; text printed normally).
- Caps bound wire bytes, decompressed bytes and line length (gzip bombs and
  oversized payloads). Fail-closed SHA-256 and size checks mean a corrupted
  stream never produces a file.
- Names are basenames sanitized of control/bidi characters; no path from the
  remote is used directly. The download root is fixed by config.
- Text-carrier lines are shell no-ops; no frame is ever executed.
- No auto-execution of received files, no quarantine-attribute or permission
  changes beyond the umask, and no notifications.
- RIP, RIS, alternate-screen entry, pane close and config reload abort active
  transfers and clean up temporaries.

### Failure model

No resume. Any mismatch, gap, interference, timeout, resize or receiver death
fails the transfer, sends `abort`, deletes temporaries, disarms, and reports the
reason in the overlay. Retrying means running the generated command again. The
failures are expected to be rare on stable links; this is a deliberate
simplification.

## Consequences

- The common “grab a log / put a script” workflow becomes one action plus one
  pasted command, in both directions, through bastions and multiplexers.
- The OSC carrier is invisible and interleaving-tolerant when it passes. The
  text carrier is the compatibility fallback and requires parser work in `vt`
  (armed, line-oriented capture with escape tolerance); that work is the main
  schedule risk and is gated by the M0 probe.
- New OSC code and `v2` rows in `docs/PROTOCOL.md`; `SECURITY.md` gains the
  in-band-transfer vector; `SMOKE.md` and `TESTING.md` gain the transfer
  matrix.
- The helper is versioned with the terminal; a stale pasted command fails with
  an actionable message.
- A 100 MB log becomes roughly 10–20 MB on the wire with gzip; terminal parser
  throughput (≥20 MB/s) and the UI decompressor can keep up, and memory stays
  bounded through streaming.
- No resume means very long transfers on unstable links restart from zero.

## Testing contract

- `internal/transfer` fuzz: arbitrary chunk boundaries, truncation, duplication,
  reordering, injected escapes/CRLF, oversized fields, token mismatch, and the
  ack window state machine; always fail closed, never allocate unbounded.
- Shell safety: every emitted text-carrier line must match the restricted
  alphabet and execute as a no-op through a real `/bin/sh` in a test.
- `vt` golden tests: unarmed output is byte-identical to today; armed
  token-matching frames are captured/suppressed; mismatched tokens and
  malformed frames print normally; caps and event-queue overflow abort.
- Integration: real `/bin/sh` plus the actual embedded helper on the other side
  of a PTY, both directions, loopback; 100 MB synthetic file; cancel; hash
  mismatch; receiver death; resize abort; input quarantine.
- Multiplexer lane (optional, skipped when absent, documented like vtdiff):
  tmux default, tmux with `allow-passthrough on`, screen.
- UI tests: arm/disarm, arming timeout, overlay content, overwrite, temp
  cleanup, no input replay.
- Benchmarks: end-to-end throughput for gzip/text and gzip/OSC, parser cost,
  and allocations per chunk; record before/after in the implementing PR.

## Milestones

- **M0 — Probe (no repository changes).** Using an installed or HEAD-built
  binary, emit OSC 8/22/1337 probes from inside the real bastion + tmux/screen
  path and record which sizes and carriers arrive. Decision gate: is the OSC
  carrier usable? If yes, the text carrier may be deferred; if no, the text
  carrier moves into the first release.
- **M1 — Receive, OSC carrier.** TXF/1 codec, token, caps, OSC handler, embedded
  helper, arm → pasted command → auto-save, temp+rename, overlay, quarantine,
  timeout/resize abort. Gate: 100 MB log through the real path with hash
  verified; Esc cancel leaves nothing behind.
- **M2 — Send, OSC carrier.** File picker, generated receiver command, ready
  handshake, windowed acks, remote temp+rename, overwrite, same UI. Gate: push a
  script through the real path; an aborted transfer leaves only no-op lines.
- **M3 — Text carrier and robustness** (if M0 requires it, or as insurance).
  Armed capture in `vt`, escape tolerance, the `try` ladder, tmux/screen matrix,
  explicit failure guidance. Gate: works without resizing where OSC is dropped.
- **M4 — Polish.** Compression tuning, already-compressed detection,
  `config.example.toml` parity, SECURITY/SMOKE/TESTING updates, benchmarks,
  tar-based directory transfers and OS notifications remain future work.

## Alternatives considered

- **zmodem/lrzsz:** proven but binary, needs both binaries, and is broken by the
  multiplexers that are central to this use case.
- **trzsz:** correct wire ideas, but requires installs on both ends.
- **Exact kitty transfer compatibility:** the remote kitten needs the kitty
  Python package; compatibility would not remove the install requirement. We
  borrow only the design (typed actions, chunked base64, compression, abort,
  quiet success).
- **Reuse OSC 1337 `File=`/`MultipartFile` for downloads:** attractive because
  the image pipeline exists, but its semantics are images, it has no
  checksum/ack/negotiation, and iTerm2's inline/download behavior is not a
  general transfer contract.
- **OSC 52 as transport:** clipboard policy, 100 KiB cap, user prompts; not a
  transport.
- **Local `ssh -J`/ProxyJump:** would make `scp` trivial but does not cover the
  attach-to-tmux-then-jump chain and the credentials involved; out of scope.
- **Manual base64 plus “decode selection”:** a useful small fallback, but not
  automation and not streamable for 100 MB.
- **PGP/signing every transfer:** rejected; transport is already SSH, hosts are
  trusted, and speed is the priority.

## Open decision gates

1. **M0 probe results** decide whether the text carrier is required in the first
   release and what OSC chunk size is safe through tmux/screen.
2. **OSC code allocation:** the working name is 5510; verify no collision and
   record the final number in `docs/PROTOCOL.md`.
3. **tmux passthrough spelling** (ESC doubling and terminator) must be confirmed
   empirically before implementing `try=2`.

## Appendix — M0 probe recipe

The probe uses only v1 features, so it never needs the changing working tree.
Build a known-good binary from the committed HEAD in a scratch copy:

```sh
rm -rf /tmp/term-probe && mkdir -p /tmp/term-probe
git archive HEAD | tar -x -C /tmp/term-probe
(cd /tmp/term-probe && go build -o /tmp/term-probe-bin ./cmd/term)
: > /tmp/empty.toml
XDG_CONFIG_HOME=/tmp/term-probe-config /tmp/term-probe-bin -config /tmp/empty.toml
```

(or use `/Applications/term.app/Contents/MacOS/term`). Paste this on the remote
host, once per environment (direct SSH as the control, tmux default, tmux with
`allow-passthrough on`, screen):

```python
import base64, random, struct, sys, zlib

out = sys.stdout.buffer
def w(b): out.write(b); out.flush()
def text(s): w(s.encode())
def osc(body, wrap=False):
    seq = b"\x1b]" + body + b"\x07"
    if wrap:  # expected tmux form: inner ESC doubled, DCS-terminated
        seq = b"\x1bPtmux;" + seq.replace(b"\x1b", b"\x1b\x1b") + b"\x1b\\"
    w(seq)

def png(n, seed):
    rnd = random.Random(seed)
    raw = bytearray()
    for _ in range(n):
        raw.append(0)
        raw.extend(bytes(rnd.getrandbits(8) for _ in range(n * 3)))
    def chunk(tag, data):
        c = tag + data
        return struct.pack(">I", len(data)) + c + struct.pack(">I", zlib.crc32(c) & 0xffffffff)
    ihdr = struct.pack(">IIBBBBB", n, n, 8, 2, 0, 0, 0)
    return (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", ihdr)
            + chunk(b"IDAT", zlib.compress(bytes(raw), 0)) + chunk(b"IEND", b""))

text("\r\n=== term OSC probe ===\r\n")
text("A) OSC 8 link: "); osc(b"8;;https://example.com"); text("PROBE-LINK")
osc(b"8;;"); text("\r\n")
osc(b"22;pointer")
text("B) OSC 22 sent: the pointer should become a hand over this pane\r\n")
for label, n in [("2K", 24), ("32K", 90), ("100K", 160), ("200K", 230)]:
    b64 = base64.b64encode(png(n, n))
    for wrap, tag in ((False, "plain"), (True, "tmux-wrapped")):
        text(f"\r\nC) OSC 1337 {label} {tag}: base64={len(b64)}\r\n")
        osc(b"1337;File=inline=1;width=4;height=4:" + b64, wrap)
osc(b"22;default")
text("\r\n=== probe done ===\r\n")
```

Record which link/pointer/plain-image/wrapped-image variants render:

- plain images up to size N → the OSC carrier works; cap chunks well below N;
- only wrapped images with `allow-passthrough on` → `try=2` is required on that
  path;
- nothing → the text carrier is required there;
- partial/garbled → treat that size as failed.

The probe deliberately tests an oversized `File=` payload (the parser cap is
1 MiB, so 200 KB is valid) because multiplexer sequence-length limits are the
real unknown.
