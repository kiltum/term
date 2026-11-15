# Code review and feature-gap analysis

Status: review only — no source files were modified (another session is active).
Date: 2026-11-15.

Scope: the `vt` core, OSC/DCS/APC security surface, UI/render/session/PTY,
config/themes/fonts/input/selection/search, build and tests, plus a comparison
with mainstream terminal emulators and a prioritised list of missing features.

> Findings are ranked by severity. Each has an exact `file:line` anchor, a
> concrete failure scenario and a suggested direction. Verify the line before
> fixing; the tree may have moved.

---

## 1. Feature comparison with other terminal emulators

### 1.1 What `term` already covers

`term`'s v1 scope is unusually complete for a young emulator:

- Truecolor / 256 / 16 colors, styled underlines (single, double, curly, dotted,
  dashed), underline color, reverse/conceal/faint/strike/overline.
- Wide characters, emoji, combining marks, grapheme clustering (mode 2027).
- Full mouse reporting (X10/1000/1002/1003, SGR/UTF-8/urxvt), focus events,
  bracketed paste, synchronized output (2026).
- Kitty keyboard protocol (all five flags) and `modifyOtherKeys`.
- Scrollback with reflow, selection/copy, scrollback search.
- Inline images: iTerm2 OSC 1337 and kitty graphics direct-stream.
- OSC 4/5/7/8/10/11/12/52/104/105/110–112/133/777, window operations, title
  stack, DECRQM/DECRQSS/XTGETTCAP/XTVERSION, X11 color spaces.
- Theme catalogue (Ghostty), config file with keybindings, multiple windows.
- Headless conformance (esctest2, vttest) and a differential harness.

That puts the **VT protocol core** roughly at WezTerm/kitty level for common
cases, ahead of Alacritty (no inline images, no sixel, simpler palette API) and
far ahead of Terminal.app. The gaps below are mostly *application* features
rather than escape-sequence features.

### 1.2 Gaps ranked by how much users ask for them

Ranking reflects how often the feature is named in "why I use kitty/WezTerm/
iTerm2/Ghostty" discussions and issue trackers; it is a product judgement, not
a measured survey.

| # | Feature | Who has it | Why it matters for `term` | Effort |
|---|---|---|---|---|
| 1 | **Tabs and splits / panes** | iTerm2, WezTerm, kitty, Ghostty, Windows Terminal, tmux (outside) | The single biggest adoption blocker. Every mainstream GUI terminal has it; users replace a terminal that cannot split. ROADMAP M4. | L |
| 2 | **Ligatures** | kitty, WezTerm, iTerm2, Ghostty, Alacritty (opted in) | Very visible for developers (Fira Code, JetBrains Mono). Requires shaping; currently explicitly absent (`internal/render`). | M |
| 3 | **Font fallback + color emoji** | all of the above | Today missing glyphs are Go Mono tofu; CJK/emoji text renders poorly with the embedded font. This is a correctness gap, not a nicety. | M |
| 4 | **Copy mode (vi-style)** | kitty, WezTerm, Ghostty, tmux | Keyboard-only selection/navigation; accessibility and remote-work staple. Selection model already exists. | S–M |
| 5 | **Linux port** | — | v1 is macOS-only. Limits users and contributors; `vt`, session, render, input are portable already. | M |
| 6 | **Sixel graphics** | iTerm2, WezTerm, kitty (via sixel), foot, xterm | Older but still emitted by `img2sixel`, `chafa`, `mpv`; kitty protocol alone does not cover them. ROADMAP v2. | M |
| 7 | **Hyperlink activation (OSC 8)** | all modern terminals | `term` parses and stores links but never underlines or opens them. Users expect Cmd+click. Security design is already written. | S–M |
| 8 | **Config reload without restart** | kitty, WezTerm, Ghostty, Alacritty | Frequent request; theme/font tweaking is painful otherwise. | S |
| 9 | **Background opacity / blur, padding, background image** | iTerm2, kitty, WezTerm, Alacritty (opacity), Ghostty (opacity) | Cosmetic but heavily requested; explicitly future work. | S–M |
| 10 | **Scrollback search UI improvements** (incremental, regex, case toggle) | iTerm2, WezTerm, kitty | Current search is a modal prompt, not incremental. | S |
| 11 | **Quick select / semantic URL selection** | iTerm2, kitty (hints), WezTerm | Cmd+click paths/URLs/hashes without a mouse drag. | S |
| 12 | **Shell integration beyond OSC 133 parsing** (prompt marks, jump-to-prompt, command status) | iTerm2, WezTerm, kitty, Ghostty | OSC 133 is parsed but not surfaced. Small UI on top of existing state. | S–M |
| 13 | **Notifications as native macOS notifications / badge** | iTerm2, Terminal.app | Current path shells out to `osascript`; no click-to-focus, no permission story. | S |
| 14 | **Accessibility (VoiceOver, high contrast, reduced motion)** | Terminal.app, iTerm2, Windows Terminal | Also a platform expectation on macOS; absent. | M |
| 15 | **Synchronized input across panes**, broadcast typing | iTerm2, kitty | Follows from splits. | S |
| 16 | **Unicode-placeholder / kitty animation**, graphics protocol completeness | kitty, WezTerm (partial) | Niche; only matters after sixel/images are solid. | M |
| 17 | **Quake/dropdown mode, global hotkey** | iTerm2, kitty, WezTerm | Power-user feature. | S |
| 18 | **Tab/window titles from OSC with activity indicators** | all | Partially present (OSC 0/2). | S |
| 19 | **Profiles / per-window settings** | iTerm2, WezTerm, kitty | Explicitly future work; needed for multiple windows to be useful. | M |
| 20 | **Terminal "restore session"**, scrollback persistence | iTerm2, WezTerm, kitty | Nice-to-have; low priority. | M |

### 1.3 Protocol-level gaps compared with the reference terminals

These are mostly deliberate (`v2`/`out` in `docs/PROTOCOL.md`) but worth stating:

- **Sixel** (v2) — the largest protocol omission versus xterm/iTerm2/foot.
- **Kitty animation, unicode placeholders, file/shared-memory transfers** —
  transfers are deliberately refused (correct security call); animation and
  placeholders are missing.
- **OSC 22 pointer shapes, OSC 50 font change** (v2) — rare, low impact.
- **DECUDK** — disabled (correct).
- **DECSIXEL, DECREQTPARM, MOUSE1016 (SGR-pixels), mode 2048** — v2; low impact.
- **Hyperlink schemes/underline/activation** — parsed but inert; see SECURITY.md.
- **Underline styles / colors, grapheme clustering, kitty keyboard** — already
  ahead of several mainstream terminals.

### 1.4 Where `term` is ahead

- Pure, headless `vt` core with a machine-checked protocol matrix and fuzz
  targets — rare in this space and the strongest foundation in the repo.
- esctest2 + vttest baselines and a differential harness — more verification
  than most young emulators have.
- Full Xcms color-space support, DECRQSS/DECDSR depth, title stacks, DECSCL
  conformance levels — parity with xterm in areas most emulators skip.

---

## 2. Findings

Severity: **critical** (data loss / hangs / exploitable), **high** (user-visible
bugs or security weaknesses in realistic use), **medium** (correctness in edge
cases, performance risk), **low** (style, hygiene, minor UX).

Line numbers refer to the tree at the time of review (2026-11-15); the other
session is still landing OSC 8 work, so re-anchor before fixing.

### 2.1 Security and resource safety

| # | Sev | Location | Finding |
|---|---|---|---|
| S1 | high | `internal/ui/ui.go:456-531` | The session mutex is held for the whole draw, including inline-image scaling (`render.go:842-848`, up to 64 MiB of scaled pixels), search bucket rebuilds and glyph rasterisation. A hostile or merely large image freezes the parser: PTY output backs up, the child blocks on write, and keypress latency leaves the <10 ms budget. Draw must happen on a snapshot outside the lock (the architecture doc already calls this out as planned). |
| S2 | high | `internal/ui/image.go:158-170` | The decoded-pixel budget (`maxImagePlacementPixels`, 64 Mi px) is checked *after* `decodeInlineImage`. A single allowed 16 Mi-pixel PNG decodes to 64 MiB while the budget is already full; a burst can spike RSS by ~128 MiB before eviction runs. Decode-after-evict, or check `ev.Width*ev.Height` against the remaining budget first. |
| S3 | medium | `internal/ui/ui.go:1413-1422` | Paste is silently truncated at 1 MiB (`maxPasteSize`). Under bracketed paste the truncated payload still gets `\x1b[201~`, so the application receives a well-formed but silently corrupted paste. Warn the user (the paste poll already sanitises and confirms) instead of trimming. |
| S4 | medium | `vt/osc.go:143-149` | OSC 7 stores the URI raw: no sanitisation, no length cap beyond the parser's 1 MiB OSC cap, and `Screen.CWD()` exposes it unchanged. It is not used for privileged actions, but any future integration (tab titles, "open here") inherits unsanitised, control-character-bearing text. Apply `oscSanitize` and a small byte cap at ingest. |
| S5 | medium | `vt/osc.go:63` | Every OSC splits its payload into up to 1024 strings (`strings.SplitN`) and each handler (`oscJoin`) re-joins them, so an OSC flood costs ~two allocations per sequence plus a map-filled `parseKittyControls` on every APC. Bounded, but this is the per-sequence cost the fuzz targets measure against a budget; a small scratch buffer would remove it. |
| S6 | low | `internal/ui/ui.go:1290-1297` | A `ModShortcut` click on a link is intercepted even when the application has mouse reporting on, so Ctrl-click in a mouse-aware TUI (nvim, tmux) is stolen. xterm convention is that shortcut-click is only for the terminal when reporting is off, or requires Shift. |
| S7 | low | `vt/csi.go:236-241` | When the kitty keyboard stack is full (16 entries), the push is silently dropped but `KittyKeyboardFlags` is still overwritten. A later pop then restores a stale value, so a program that pushes 17 times loses its base flags. Either refuse the push and keep the flags, or consume the oldest entry. |

Good news: the OSC 52 path, kitty/inline-image transfer refusals (`t=f/t=t/t=s`
→ `EBADF`), `file:`/`javascript:` scheme rejection, zlib inflation bounds,
cluster/link table caps, XTGETTCAP bounds and the osascript argv separation all
match `docs/SECURITY.md`. No path was found that escapes a cap or reflects
untrusted text into a response.

### 2.2 Robustness: amplification from small input

The core is pure and never panics on hostile input, but several operations are
`O(input × work)` with no clamp on the work term. They are not memory bugs —
they are CPU-stall bugs, and terminal output is untrusted.

| # | Sev | Location | Finding |
|---|---|---|---|
| R1 | high | `vt/screen.go:1189-1203` (`scrollRegionDown`) and `:1172-1186` (`scrollRegionUp`) | With a regional scroll region, `CSI 500 T` runs 500 iterations of a full-region row copy plus `fixWideLine` over every row once per call. At 1000×500 with margins that is ~4 GiB of memcpy for an 8-byte sequence — seconds of frozen terminal. Clamp `n` to the region height *before* looping (it already is, but the loop still repeats the copy `n` times; use a rotate or a single memmove of `n*rowWidth` bytes). |
| R2 | medium | `vt/screen.go:947-954` (`moveBack`) | `CSI 999999 D` with reverse-wrap on loops `cols*rows` times (500k at the limit) per sequence. The clamp to one screen is defensible; the per-step full `backspace` path (margins, pending wrap, marks) is the cost. A direct arithmetic path for the no-margin case would bound it to O(n). |
| R3 | medium | `vt/screen.go:1828-1852` (`repeatLast`) | `CSI 999999 b` repeats a wide cluster 500k times, each doing `placeText` → erase checks → cluster intern. Bounded by `cols*rows`, still ~500k cell writes per sequence; fine alone, pathological under an output flood. |
| R4 | medium | `vt/screen.go:2052-2287` (`reflowPrimary`) | Every width change copies the entire document (scrollback + visible) into `all`, builds a joined cell stream per logical line, and `reflowCells` allocates a fresh `[]Cell` per output row. 10k lines × 80 cells × 24 B ≈ 19 MB of allocation per resize, and window drags deliver one resize per mouse move. The <50 ms budget will not hold at the default scrollback on a slow machine; at minimum reuse buffers and coalesce resizes in the UI. |
| R5 | low | `vt/screen.go:41-49` / `:1135` | Every scrolled-in line allocates a full `[]Cell` (`newLine`) and `scrollUp` assigns a new one per row, so a `yes`-style flood allocates one row per line scrolled (80 cells × 24 B ≈ 2 KB per line, ~1 MB/s at 500 lines/s). Consider a line pool or reusing the evicted line, since scrollback already hands ownership away. |
| R6 | low | `internal/render/render.go:790`, `:842`, `:644-679` | `drawImages` copies and sorts the placement slice on every frame, `TakeDamage` allocates `Rows` every frame (`screen.go:503-516`), and a search or selection change rebuilds `indexRanges` maps. Small, but this is the per-frame allocation the performance budget implicitly forbids. |

### 2.3 Correctness bugs

| # | Sev | Location | Finding |
|---|---|---|---|
| C1 | medium | `internal/ui/ui.go:506-510` | Search results are dropped only when `ScrollbackTotal()` changes. ED 3 (`clearScrollback`, `vt/screen.go:1446`) empties the retained scrollback without touching `total`, so matches and the current-match highlight keep pointing at rows that no longer exist. They clamp to blank rows; the renderer highlights nothing but Cmd+G still reports stale positions. Also invalidate on `ScrollbackLen()` shrinking. |
| C2 | medium | `internal/render/render.go:734-737` | The glyph cache flushes wholesale at `maxGlyphs` (4096), so a terminal that cycles 4097 distinct clusters (CJK pages, emoji pickers) re-rasterises every glyph on every page. Not a leak, but a visible stutter; an LRU (the image cache already has one) fixes it. |
| C3 | medium | `internal/ui/ui.go:397-421` | The window-vs-core resize reconciliation uses `winCols/winRows` from `gtx.Constraints.Max` but `lastCols/lastRows` from `sess.Resize`. On a core-initiated resize (`CSI 8 t`) the UI calls `w.Option(app.Size(...))` asynchronously; until the window actually resizes, every frame re-derives the old `winCols` and can ping-pong a Resize at 120 Hz. Track "pending window resize" and skip the window-derived branch until the size event lands. |
| C4 | low | `internal/ui/ui.go:1168-1187` | Double/triple-click detection compares `time.Duration` from `pointer.Event.Time`, which is monotonic-only on some Gio backends; the `at >= a.clickTime` guard handles wraps but the 400 ms window is untested for multi-touch/trackpad tap-to-click. Minor. |
| C5 | low | `internal/selection/selection.go:369` | `Text` trims trailing spaces per row before joining, so a selection that ends mid-row loses intentional trailing spaces the user selected — matches several terminals, but xterm copies them. Document the choice or copy exactly. |
| C6 | low | `internal/ui/ui.go:1006-1027` | `runSearch` scans the whole document synchronously under the session lock (up to 10k matches × full line text), on the frame goroutine via `pollSearchPrompt`. A large scrollback with a one-character query stalls a frame; move it to a goroutine that snapshots rows, or bound `MaxRows` from config. |
| C7 | low | `internal/input/input.go:628-645` | `encodeRune` returns `nil` for Ctrl+*non-letter* combinations with no control byte (e.g. Ctrl+- on US layouts), silently dropping the key. xterm sends the raw byte for some of these. Verify against xterm and document. |
| C8 | low | `internal/keybind/keybind.go:143` | `ParseKey` splits on `"+"`, so the `+` key itself cannot be bound (`"+"` → empty first token). Users cannot bind `ctrl++` for font-increase without the `equal` alias. Accept a trailing `"plus"` token or a quoted form. |
| C9 | low | `internal/config/config.go:334` | `applyKeybindings` merges over `keybind.Defaults()` and then `Validate` re-checks theme/font, but `-font-size` from the CLI is applied *after* `Load` and never re-validated; `term -font-size 100000` reaches the renderer clamp instead of failing with the config error the file would produce. Validate CLI overrides with the same rule. |

### 2.4 Maintainability and "ugly code"

| # | Sev | Location | Finding |
|---|---|---|---|
| M1 | high | `vt/screen.go` (2437 lines), `internal/ui/ui.go` (1770), `internal/render/render.go` (1070) | Three god-files hold most of the system. `screen.go` mixes grid storage, scrollback ring, cursor movement, editing, erase, printing/cluster logic, margins, alt screen, reflow and DEC graphics. `ui.go` mixes the Gio event loop, input routing, selection, search, images, confirmations and font zoom. This is the main obstacle to tabs/splits (roadmap M4): the next feature will make them worse. Split along the seams that already exist in the comments (scrollback.go, reflow.go, print.go, mouse.go, search.go in `ui`). |
| M2 | medium | `vt/csi.go:8-105` | CSI dispatch is a nested intermediate-byte × final-byte switch; adding a sequence touches three places (parser, this switch, protocol registry). A small table of `{inter, final, prefix} → handler` would make extension mechanical and the coverage test easier to keep honest. |
| M3 | medium | `vt/screen.go:604-713` | `resetState`/`reset`/`softReset` each enumerate fields by hand, and `Screen` has ~60 fields. Every new field must be added to all three (or DECSTR/RIS silently keep it). A single `resetFieldPolicy` table or a "zero the state struct, then reapply config" split would make forgetting impossible. This class of bug is exactly what `resetState`'s hand-maintained list invites. |
| M4 | medium | `internal/ui/ui.go:109-191` (`appState`) | `appState` holds 15+ pieces of independent state (scroll, selection, search, images, confirms, click chain, drag auto-scroll) in one flat struct, mutated from the frame goroutine and read from effect goroutines. The `searchPrompt`/`confirm` channels are the right pattern; the rest should be grouped (a `searchState`, `selectionState`, `imageState`) so ownership and the locked/unlocked boundary are visible. |
| M5 | medium | `vt/screen.go:157-277` | Mode state is spread over `modes Modes`, `extraModes [128]bool`, `ansiModes [32]bool`, `savedModes`, `conformanceLevel`, `usingAlt` and `fullscreen`, with `modeState` re-encoding the mapping a third time. Three parallel representations of the same concept is where DECRQM/DECSET drift comes from; the esctest2 cluster work already fought this. A single `mode` value type with get/set/save would collapse it. |
| M6 | low | `vt/screen.go:265-277` | `Screen` mixes document state, protocol state, graphics bookkeeping and window modelling in one type, and `SetCellSize`/`SetScrollback`/`SetDefaultColors` are config-style setters on the terminal state. After the god-file split, a `windowState` and `imageState` sub-struct would make the layers explicit. |
| M7 | low | `internal/render/render.go:50-64` | Selection and search colors are package-level vars with fixed alphas, partially overridden through `View`; there is no way to theme search colors. Fine for v1, but document it as a known limitation next to the `View` fields. |
| M8 | low | `internal/ui/ui.go:748-750`, `internal/input` | `routeKey` owns the macOS EditEvent duplicate-suppression policy (`held`, `claimEdit`) with a four-comment explanation and no dedicated test file section. This is the most platform-fragile logic in the repo; it deserves a table test per Gio delivery order. |
| M9 | low | `internal/render/render.go:26` | `render` imports `internal/selection` only for `Range`/`Point`; the renderer would be simpler and more reusable if the highlight were expressed as row/col spans. Not urgent. |

### 2.5 Tests, build and repo hygiene

| # | Sev | Location | Finding |
|---|---|---|---|
| T1 | high | `.gitignore` vs tracked files | `config.user.toml`, `/*.html`, `/*.xhtml` are ignored but already tracked (`git ls-files` lists them): iTerm2/kitty protocol reference dumps and a personal config. They are stale, large reference material inside the module; `git rm --cached` them (the .gitignore comment already says so). |
| T2 | medium | `internal/themes/` | ~3.2 MB of embedded themes plus hand-written plist/bplist/YAML/kitty parsers and `detect.go` sniffing. This is the package with the least fuzz coverage and the most input surface (third-party theme files). Add a fuzz target over `LoadFile`/`sniffContent` and a panic test for truncated bplist. |
| T3 | medium | `docs/TESTING.md` | CI runs the fuzz targets weekly, but nothing fuzzes `internal/render` image scaling, `internal/themes`, `internal/config` (TOML decode) or `internal/search` (adversarial `Wrapped`). The caps in `search.go` (`maxLogicalRows`, `maxDocumentRows`) exist but only unit tests exercise them. |
| T4 | low | `cmd/term/main.go:145-165` | `opts.NewWindow` calls `startWindow("", nil)`, which reuses the closed-over `opts` including the `-e` value? It does not (it passes `""`), but it also silently ignores `-e` for new windows — correct per the comment, worth asserting in a test. |
| T5 | low | `internal/ui/ui.go:211-246` | `windowSet` is process-global mutable state; tests run in one process, so a leaked window from a failed test poisons later runs. Guard with a `t.Cleanup` helper or make it injectable. |
| T6 | low | `internal/config` ↔ `vt` | `config` imports `vt` for `ParseColor` and `DefaultScrollback`; that is allowed by the layering, but it means the config schema and the core's color parser are coupled. Fine for now; note it before `vt` API stabilisation (ADR 0001). |

### 2.6 Things verified as *not* bugs (so they don't get "fixed")

- `s.imagePlacements[:0]` / `[:0]` filter idioms in `clearScrollback`, `removeImagePlacements`, `applyMovedImages` and `handleImageEvent` are safe forward copies.
- `session.readLoop` copies the reply before unlocking; `Screen.Write`'s buffer is reused, so the copy is required, not wasteful.
- `vt` never panics on the fuzz corpus; caps on clusters, links, replies, events and images are all enforced before allocation.
- The parser's chunk invariance holds for the cases inspected; `feedString` caps every string family at 1 MiB.
- Kitty `a=t` vs `a=T`, `q=1/2` reply suppression and the `EBADF` transfer refusal match the protocol.

---

## 3. Suggested order of work

1. **Release blockers (security/perf):** S1 (draw outside the lock), R1 (scroll
   region amplification), S2 (decode budget), S4 (OSC 7 sanitisation), T1
   (tracked artifacts).
2. **Correctness:** C1 (search invalidation), C3 (resize ping-pong), C9
   (CLI validation), S3 (paste truncation), S7 (kitty stack).
3. **Structure before M4:** M1 split (screen/reflow/print; ui state groups),
   M3 reset policy, M5 mode representation. Doing tabs/splits first will
   multiply the debt.
4. **Tests:** T2/T3 fuzz targets for themes/render/config/search, M8 table
   tests for the EditEvent handshake.
5. **Features:** the roadmap order is reasonable, but insert **font fallback +
   color emoji** and **ligatures** ahead of sixel — they affect everyday
   rendering, while sixel affects a niche of tools. Tabs/splits remain the
   adoption gate; design them together with the lock-free snapshot (S1).

