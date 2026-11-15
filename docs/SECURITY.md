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
| OSC 8 hyperlinks | Phishing via misleading display text | Allow only `http`, `https`, `mailto`; `file:` asks; others dropped; never auto-open |
| OSC 9 / 777 notifications | Spam, spoofed system notices | Rate-limited, sanitized, labeled with the session name |
| OSC 1337 / kitty graphics | Memory exhaustion, decompression bombs, local file reads | Dimension and byte caps; inline transfers only; file/shared-memory transfers refused; rejected images discarded |
| OSC 50 font change | UI spoofing / font bugs | v2; requires explicit opt-in |
| OSC 7 cwd | Misleading shell integration | Accepted for display only; never used for privileged actions |
| DCS DECUDK | Keystroke injection | **Disabled** |
| PM (`ESC ^`) | Smuggling | Consumed and discarded |
| Paste | Accidental command execution | Bracketed paste; multiline/control-char paste warns |
| URL opening | Command execution via unusual schemes | Scheme allowlist + confirmation dialog |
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
- **OSC 52 queries** are denied in v1; a terminal has no safe way to distinguish
  a legitimate probe from exfiltration.

## Hyperlinks

- Parse and store OSC 8 URIs only if the scheme is allowlisted.
- Render hyperlink contents with a visible underline; never let display text
  masquerade as a different destination without user inspection.
- On activation, show the full URI (scheme and host at minimum) in a
  confirmation or status UI.
- `file:` URIs require confirmation and are opened with the default handler,
  never executed.
- Strip control characters and bidirectional overrides from displayed URIs;
  show them escaped if present.

## Images and graphics protocols

- Only inline data is accepted. kitty `t=f`, `t=t` and `t=s` file, temporary
  file and shared-memory transfers are refused with the same `EBADF` response,
  so terminal output cannot read local files through the graphics protocol.
- Caps: 32 MiB per image, 64 MiB of stored kitty images, 16 Mi pixels and 16384
  pixels per side. The core rejects impossible dimensions before allocating;
  the UI keeps at most 32 decoded placements and a 64 Mi-pixel decoded budget.
- The core reads only an image header for sizing, then hands the bytes to the
  application. `internal/ui` enforces the same limits again before decoding.
- No network fetch; all image data is inline in the sequence.
- Decoded images are session-scoped and cleared on terminal reset and
  alternate-screen entry; resizing keeps them.
- Sixel and other OSC 1337 features remain out of scope.

## Paste

- Pasted text is wrapped in bracketed-paste markers when the application
  enables mode 2004.
- If the clipboard text contains newlines or C0 controls and the application is
  at a shell prompt, the UI warns before sending; the check is configurable but
  on by default.
- The exact rule is implemented once in
  `internal/policy.PasteNeedsWarning`: warn when the text contains LF, CR or any
  other C0 control other than horizontal tab, plus DEL. Tabs and printable
  UTF-8 do not warn. Bracketed paste does not suppress the warning, because the
  unsafe bytes are still delivered to the application in one chunk.
- Paste is never converted into key presses (no synthetic Enter).

## Notifications and title changes

- Titles (OSC 0/1/2) are sanitized: control characters stripped, length capped.
  `internal/policy.SanitizeText` strips C0/C1 controls, DEL and bidirectional
  controls (LRM, RLM, ALM, embeddings/overrides and isolates) and caps runes.
- Notifications are rate-limited per session and never include arbitrary
  actionable links. Bells and notifications use separate token buckets so one
  cannot starve the other.
- The macOS backend (`internal/platform`) shows notifications through
  `osascript`; the session label is the notification title so a spoofed
  notification is identifiable. Text is passed as a separate argv value, never
  interpolated into the AppleScript source.
- OSC 52 confirmation prompts use the same argv passthrough: the untrusted
  clipboard excerpt is never part of the script source. Decoded payloads over
  100 KiB are denied without prompting.

## Shell integration

- OSC 133 prompt/command markers are used for navigation and exit-code display
  only.
- Integration scripts are opt-in and installed explicitly; nothing is injected
  into the user's shell without consent.
- The terminal does not execute anything based on OSC 133 metadata.

## Debug logging

- Escape-sequence logging is opt-in, truncates payloads, and must never record
  clipboard contents or OSC 52 payloads.
- Crash reports must not embed screen contents by default.

## Reporting

Security issues should go to the maintainers privately rather than a public
issue. A `SECURITY.md` contact will be added before the first release.
