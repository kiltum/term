# Protocol support matrix

This file is the contract for protocol support. Every row has an **ID**, and
`TestProtocolCoverage` in `vt/protocol_coverage_test.go` parses this file and
enforces the contract: every `v1` ID must be registered in
`protocolTestRegistry` against at least one existing Go test. Tests may be
grouped, so several IDs can map to the same test and a test does not need to be
named `TestProtocol_<ID>`. A row moves to `v1` only when the registry entry and
the named test exist and pass.

Status legend:

- **v1** — required before the first release
- **v2** — planned after v1
- **out** — intentionally not supported (documented so it is a decision, not a
  gap)

## C0 controls

| ID | Seq | Name | Notes | Status |
|---|---|---|---|---|
| C0-BEL | `0x07` | BEL | Bell/notification hook; rate-limited | v1 |
| C0-BS | `0x08` | BS | Move left, no erase, respect margins; crosses soft-wrapped rows | v1 |
| C0-HT | `0x09` | HT | Advance to next tab stop | v1 |
| C0-LF | `0x0A` | LF | Line feed; scroll at bottom margin | v1 |
| C0-VT | `0x0B` | VT | Treated as LF | v1 |
| C0-FF | `0x0C` | FF | Treated as LF | v1 |
| C0-CR | `0x0D` | CR | Column 0 (or left margin) | v1 |
| C0-SOSI | `0x0E`/`0x0F` | SO/SI | Shift G1/G0; enables DEC graphics | v1 |
| C0-CANSUB | `0x18`/`0x1A` | CAN/SUB | Abort an in-progress CSI/OSC/DCS | v1 |
| C0-ESC | `0x1B` | ESC | Begin a sequence | v1 |
| C0-DEL | `0x7F` | DEL | Ignored in the data stream | v1 |

## ESC sequences

| ID | Seq | Name | Notes | Status |
|---|---|---|---|---|
| ESC-DECSC | `ESC 7` | DECSC | Save cursor, attributes, charset | v1 |
| ESC-DECRC | `ESC 8` | DECRC | Restore saved state | v1 |
| ESC-IND | `ESC D` | IND | Index (down, scroll at bottom) | v1 |
| ESC-NEL | `ESC E` | NEL | Next line (CR + LF semantics) | v1 |
| ESC-HTS | `ESC H` | HTS | Set tab stop | v1 |
| ESC-RI | `ESC M` | RI | Reverse index (up, scroll at top) | v1 |
| ESC-RIS | `ESC c` | RIS | Full reset | v1 |
| ESC-DECALN | `ESC # 8` | DECALN | Fill screen with `E`; alignment test | v1 |
| ESC-DECBI | `ESC 6` | DECBI | Back index; scrolls within left/right margins | v1 |
| ESC-DECFI | `ESC 9` | DECFI | Forward index; scrolls within left/right margins | v1 |
| ESC-DECKPAM | `ESC =` | DECKPAM | Application keypad | v1 |
| ESC-DECKPNM | `ESC >` | DECKPNM | Numeric keypad | v1 |
| ESC-SS2 | `ESC N` | SS2 | Single shift G2 | v2 |
| ESC-SS3 | `ESC O` | SS3 | Single shift G3 | v2 |
| ESC-DECID | `ESC Z` | DECID | Reply with DA1 | v1 |
| ESC-SPA | `ESC V` | SPA | Start protected area (ISO) | v1 |
| ESC-EPA | `ESC W` | EPA | End protected area (ISO) | v1 |
| ESC-DCS | `ESC P` | DCS | Enter DCS string | v1 |
| ESC-OSC | `ESC ]` | OSC | Enter OSC string | v1 |
| ESC-PM | `ESC ^` | PM | Consume and discard | out |
| ESC-APC | `ESC _` | APC | Enter APC string (kitty graphics) | v1 |
| ESC-ST | `ESC \` | ST | String terminator | v1 |

## CSI — cursor, editing and scrolling

| ID | Seq | Name | Notes | Status |
|---|---|---|---|---|
| CSI-CUU | `CSI Ps A` | CUU | Cursor up, clamp at margin | v1 |
| CSI-CUD | `CSI Ps B` | CUD | Cursor down | v1 |
| CSI-CUF | `CSI Ps C` | CUF | Cursor forward; crosses soft-wrapped rows | v1 |
| CSI-CUB | `CSI Ps D` | CUB | Cursor back; crosses soft-wrapped rows | v1 |
| CSI-CNL | `CSI Ps E` | CNL | Next line | v1 |
| CSI-CPL | `CSI Ps F` | CPL | Previous line | v1 |
| CSI-CHA | `CSI Ps G` | CHA | Absolute column | v1 |
| CSI-CUP | `CSI Pl;Pc H` | CUP | Absolute position | v1 |
| CSI-HVP | `CSI Pl;Pc f` | HVP | Same as CUP | v1 |
| CSI-CHT | `CSI Ps I` | CHT | Forward tab stops | v1 |
| CSI-CBT | `CSI Ps Z` | CBT | Backward tab stops | v1 |
| CSI-HPA | ``CSI Ps ` `` | HPA | Horizontal position absolute | v1 |
| CSI-HPR | `CSI Ps a` | HPR | Horizontal position relative | v1 |
| CSI-VPA | `CSI Ps d` | VPA | Vertical position absolute | v1 |
| CSI-VPR | `CSI Ps e` | VPR | Vertical position relative | v1 |
| CSI-ED | `CSI Ps J` | ED | Erase display (0/1/2/3) | v1 |
| CSI-EL | `CSI Ps K` | EL | Erase line (0/1/2) | v1 |
| CSI-DECSED | `CSI ? Ps J` | DECSED | Selective erase display | v1 |
| CSI-DECSEL | `CSI ? Ps K` | DECSEL | Selective erase line | v1 |
| CSI-IL | `CSI Ps L` | IL | Insert lines | v1 |
| CSI-DL | `CSI Ps M` | DL | Delete lines | v1 |
| CSI-DCH | `CSI Ps P` | DCH | Delete characters | v1 |
| CSI-ICH | `CSI Ps @` | ICH | Insert characters | v1 |
| CSI-ECH | `CSI Ps X` | ECH | Erase characters | v1 |
| CSI-SU | `CSI Ps S` | SU | Scroll up | v1 |
| CSI-SD | `CSI Ps T` | SD | Scroll down | v1 |
| CSI-REP | `CSI Ps b` | REP | Repeat preceding graphic character; with mode 2027 on, a grapheme cluster repeats as one cluster. Clamped to one screenful | v1 |
| CSI-TBC | `CSI Ps g` | TBC | Clear tab stops | v1 |
| CSI-SCOSC | `CSI s` | SCOSC | Save cursor (without DECLRMM) | v1 |
| CSI-SCORC | `CSI u` | SCORC | Restore cursor | v1 |
| CSI-DECSTBM | `CSI Pt;Pb r` | DECSTBM | Set top/bottom margins | v1 |
| CSI-DECSLRM | `CSI Pl;Pr s` | DECSLRM | Set left/right margins (mode 69) | v1 |
| CSI-DECSCUSR | `CSI Ps SP q` | DECSCUSR | Cursor style | v1 |
| CSI-DECSCA | `CSI Ps " q` | DECSCA | Select character protection (0/2 off, 1 on) | v1 |
| CSI-DECSCL | `CSI Ps ; Ps " p` | DECSCL | Set VT conformance level; performs a reset | v1 |
| CSI-DECCRA | `CSI ... $ v` | DECCRA | Copy rectangular area; origin-aware, clipped | v1 |
| CSI-DECFRA | `CSI Pch;... $ x` | DECFRA | Fill rectangular area with a character | v1 |
| CSI-DECERA | `CSI ... $ z` | DECERA | Erase rectangular area | v1 |
| CSI-DECSERA | `CSI ... $ {` | DECSERA | Selective erase; respects DECSCA | v1 |
| CSI-DECIC | `CSI Ps ' }` | DECIC | Insert columns within margins | v1 |
| CSI-DECDC | `CSI Ps ' ~` | DECDC | Delete columns within margins | v1 |
| CSI-SGR | `CSI ... m` | SGR | See the SGR table | v1 |
| CSI-SM | `CSI Ps h` | SM | Set ANSI mode | v1 |
| CSI-RM | `CSI Ps l` | RM | Reset ANSI mode | v1 |
| CSI-DECSET | `CSI ? Ps h` | DECSET | Set private mode | v1 |
| CSI-DECRST | `CSI ? Ps l` | DECRST | Reset private mode | v1 |

## CSI — reports, queries and window operations

| ID | Seq | Name | Notes | Status |
|---|---|---|---|---|
| CSI-DSR | `CSI Ps n` | DSR | 5 → `CSI 0 n`; 6 → cursor position report | v1 |
| CSI-DECDSR | `CSI ? Ps n` | DECDSR | 6 cursor+page, 15 printer, 25 UDK, 26 keyboard, 55/56 locator, 62 macro space, 63 checksum, 75 integrity, 85 sessions | v1 |
| CSI-DA1 | `CSI Ps c` | DA | Primary device attributes | v1 |
| CSI-DA2 | `CSI > Ps c` | DA2 | Secondary device attributes | v1 |
| CSI-DA3 | `CSI = Ps c` | DA3 | Tertiary device attributes | v1 |
| CSI-XTVERSION | `CSI > Ps q` | XTVERSION | Reply `DCS > \| name version ST` | v1 |
| CSI-DECRQM | `CSI Ps $ p` / `CSI ? Ps $ p` | DECRQM | Mode state report; unanswered below VT300 | v1 |
| CSI-XTSAVE | `CSI ? Pm s` | XTSAVE | Save DEC private mode state | v1 |
| CSI-XTRESTORE | `CSI ? Pm r` | XTRESTORE | Restore DEC private mode state | v1 |
| CSI-DECRQCRA | `CSI Pi;Pp;Pt;Pl;Pb;Pr * y` | Rectangle checksum | Reply `DCS Pi ! ~ xxxx ST`; origin-aware | v1 |
| CSI-WINOPS-SIZE | `CSI 18 t` | Report text area size in chars | Reply `CSI 8;rows;cols t` | v1 |
| CSI-WINOPS-PIXELS | `CSI 14 t` | Report text area size in pixels | Reply `CSI 4;h;w t` | v1 |
| CSI-WINOPS-CELL | `CSI 16 t` | Report cell size in pixels | Reply `CSI 6;h;w t` | v1 |
| CSI-WINOPS-TITLE | `CSI 22;Ps t` / `CSI 23;Ps t` | Title stack push/pop (0 both, 1 icon, 2 window) | v1 |
| CSI-WINOPS-RESIZE | `CSI 8;rows;cols t` | Resize text area in characters | 0 = maximum, omitted = keep; the UI asks the window manager to match | v1 |
| CSI-WINOPS-PIXELRESIZE | `CSI 4;h;w t` | Resize text area in pixels | Converted through the cell size; the UI adopts the grid size | v1 |
| CSI-WINOPS-SCREENPIXELS | `CSI 15 t` | Report screen size in pixels | Reply `CSI 5;h;w t` | v1 |
| CSI-WINOPS-SCREENCHARS | `CSI 19 t` | Report screen size in chars | Reply `CSI 9;rows;cols t` | v1 |
| CSI-WINOPS-STATE | `CSI 1 t` / `CSI 2 t` / `CSI 11 t` | De-iconify, iconify, report state | Core models the state | v1 |
| CSI-WINOPS-MOVE | `CSI 3;x;y t` / `CSI 13 t` | Move window / report position | Core models the position | v1 |
| CSI-WINOPS-MAXIMIZE | `CSI 9;Ps t` | Maximize (H/V/both) or restore | 0 restore, 1 both, 2 vertical, 3 horizontal | v1 |
| CSI-WINOPS-FULLSCREEN | `CSI 10;Ps t` | Fullscreen enter/exit/toggle | 0 exit, 1 enter, 2 toggle | v1 |
| CSI-DECSLPP | `CSI Ps t` | Set lines per page | Ps >= 24; resizes the text area | v1 |
| CSI-XTSMTITLE | `CSI > Pp;Pq t` / `T` | Title encoding modes | Hex or UTF-8 for set and report | v1 |
| CSI-DECREQTPARM | `CSI Ps x` | DECREQTPARM | Reply with terminal parameters | v2 |
| CSI-DECLL | `CSI Ps q` | DECLL | Keyboard LEDs | out |

## SGR

All of the following are **v1** unless noted. Colon sub-parameters are accepted
where xterm defines them (`38:2::r:g:b`, `38:5:n`, `4:3`).

SGR is a single CSI command, so the contract row and coverage registry entry
are the `CSI-SGR` row above; it is mapped to the grouped `TestSGR*` suite and
`TestDECRQSS`. This parameter table intentionally has no per-parameter ID/status
columns: adding them would duplicate the same registry entry without adding a
machine-checked test. Rows marked v2 are not implemented yet.

| Seq | Meaning | Notes |
|---|---|---|
| `0` | Reset | Clears attributes and colors |
| `1` | Bold | Also brightens the 16-color palette |
| `2` | Faint | Dimmed foreground |
| `3` / `23` | Italic on/off | |
| `4` / `24` | Underline on/off | |
| `4:0`–`4:5` | Underline styles | none, single, double, curly, dotted, dashed |
| `5` / `25` | Blink on/off | Renderer-controlled; may be disabled |
| `6` | Rapid blink | Mapped to blink |
| `7` / `27` | Reverse on/off | |
| `8` / `28` | Conceal on/off | Foreground equals background |
| `9` / `29` | Strikethrough on/off | |
| `21` | Double underline | Follow xterm; do not interpret as "bold off" |
| `22` | Normal intensity | Clears bold and faint |
| `30`–`37` | Foreground | Palette 0–7 |
| `38;5;n` / `38:5:n` | 256-color foreground | |
| `38;2;r;g;b` / `38:2::r:g:b` | Truecolor foreground | |
| `39` | Default foreground | |
| `40`–`47` | Background | Palette 0–7 |
| `48;5;n` / `48:5:n` | 256-color background | |
| `48;2;r;g;b` / `48:2::r:g:b` | Truecolor background | |
| `49` | Default background | |
| `51` / `54` | Framed on/off | v2 |
| `52` / `54` | Encircled on/off | v2 |
| `53` / `55` | Overline on/off | |
| `58;5;n` / `58;2;r;g;b` | Underline color | |
| `59` | Default underline color | |
| `90`–`97` | Bright foreground | Palette 8–15 |
| `100`–`107` | Bright background | Palette 8–15 |

## DEC private modes (`CSI ? Ps h/l`)

| ID | Mode | Name | Notes | Status |
|---|---|---|---|---|
| DECCKM | 1 | Application cursor keys | | v1 |
| DECSCNM | 5 | Reverse video | | v1 |
| DECOM | 6 | Origin mode | Cursor relative to margins | v1 |
| DECAWM | 7 | Auto-wrap | | v1 |
| DECARM | 8 | Autorepeat | Accepted, no effect | v1 |
| DECSTBM-69 | 69 | DECLRMM | Enables DECSLRM | v1 |
| DECCOLM | 3 | 132-column mode | Gated by mode 40 (Allow80To132); resizes between 80 and 132 columns | v1 |
| DECCKM-X10 | 9 | X10 mouse | Press-only reporting | v1 |
| DECNKM | 66 | Application keypad | Mode state is tracked and reported; keypad key encoding is v2 | v2 |
| DECTCEM | 25 | Cursor visible | | v1 |
| DECCKM-BLINK | 12 | Cursor blink | | v1 |
| ALT47 | 47 | Alternate screen | No cursor save | v1 |
| ALT1047 | 1047 | Alternate screen | Clears on entry on some terminals | v1 |
| ALT1048 | 1048 | Save/restore cursor | | v1 |
| ALT1049 | 1049 | Alternate screen + cursor | Preferred by modern apps | v1 |
| MOUSE1000 | 1000 | VT200 mouse | Press/release | v1 |
| MOUSE1002 | 1002 | Button-event mouse | Drag tracking | v1 |
| MOUSE1003 | 1003 | Any-event mouse | All motion | v1 |
| MOUSE1005 | 1005 | UTF-8 mouse | | v1 |
| MOUSE1006 | 1006 | SGR mouse | Preferred encoding | v1 |
| MOUSE1015 | 1015 | urxvt mouse | | v1 |
| MOUSE1016 | 1016 | SGR-pixels mouse | | v2 |
| FOCUS1004 | 1004 | Focus events | | v1 |
| META1034 | 1034 | Meta sends ESC | xterm-compatible | v1 |
| ALT1036 | 1036 | Alt sends ESC | | v1 |
| ALT1039 | 1039 | Alt sends ESC (variant) | Follow xterm semantics | v1 |
| BRACKETPASTE | 2004 | Bracketed paste | | v1 |
| SYNCOUT | 2026 | Synchronized output | Buffer frames; safety timeout | v1 |
| GRAPHEME | 2027 | Grapheme clustering | On by default; when set, a cell stores a cluster and wide sequences occupy the cluster width. With it reset, widths follow wcwidth: regional indicators are one column each, ZWJ/combining marks are zero-width, and flag/ZWJ sequences stay separate cells so line editors stay aligned | v1 |
| INBAND-RESIZE | 2048 | In-band resize reports | | v2 |

## ANSI modes (`CSI Ps h/l`)

| ID | Mode | Name | Notes | Status |
|---|---|---|---|---|
| IRM | 4 | Insert mode | | v1 |
| LNM | 20 | Line feed/new line | Accepted; xterm behavior | v1 |

## OSC

| ID | Seq | Name | Notes | Status |
|---|---|---|---|---|
| OSC0 | `OSC 0;t ST` | Icon + window title | Sanitized | v1 |
| OSC1 | `OSC 1;t ST` | Icon title | Sanitized | v1 |
| OSC2 | `OSC 2;t ST` | Window title | Sanitized | v1 |
| OSC4 | `OSC 4;i;spec ST` | Palette set/query | `?` queries; indices 256+ are special colors; accepts `#`, `rgb:`, `rgbi:` and the CIE/TekHVC color spaces | v1 |
| OSC5 | `OSC 5;i;spec ST` | Special color set/query | xterm special-color table; `?` queries | v1 |
| OSC7 | `OSC 7;uri ST` | Current working directory | Display/integration only | v1 |
| OSC8 | `OSC 8;params;uri ST` | Hyperlinks | `http`/`https`/`mailto` only; sanitized + capped; underlined; Command-click (Ctrl-click where the platform shortcut is Ctrl and the application is not using the mouse) confirms the full URI | v1 |
| OSC9 | `OSC 9;text ST` | Notification | Rate-limited, sanitized | v1 |
| OSC10 | `OSC 10;spec ST` | Foreground color set/query | Repeated specs set fg, bg, cursor; X11 color spaces | v1 |
| OSC11 | `OSC 11;spec ST` | Background color set/query | Repeated specs advance to the cursor color | v1 |
| OSC12 | `OSC 12;spec ST` | Cursor color set/query | | v1 |
| OSC22 | `OSC 22;shape ST` | Pointer shape | Sanitized name; the UI maps it to a platform cursor and consumes unknown names | v1 |
| OSC50 | `OSC 50;font ST` | Font change | Sanitized family name; enabled by default, `font-osc50 = false` disables it | v1 |
| OSC52 | `OSC 52;c;data ST` | Clipboard | Ask on write; deny reads | v1 |
| OSC104 | `OSC 104;i ST` | Reset palette entries | Empty list resets all | v1 |
| OSC105 | `OSC 105;i ST` | Reset special colors | Special-color table | v1 |
| OSC110 | `OSC 110 ST` | Reset foreground | Restores the configured default | v1 |
| OSC111 | `OSC 111 ST` | Reset background | Restores the configured default | v1 |
| OSC112 | `OSC 112 ST` | Reset cursor color | Restores the configured default | v1 |
| OSC133 | `OSC 133;X ST` | Shell integration | A/B/C/D prompt marks | v1 |
| OSC1337-IMG | `OSC 1337;File=...` / `MultipartFile` | iTerm2 inline images | Inline PNG/JPEG/GIF; cell/px/% sizing; 32 MiB image cap | v1 |
| OSC1337 | other `OSC 1337;...` | iTerm2 proprietary | Ignored | out |
| OSC777 | `OSC 777;notify;...` | Desktop notifications | `notify` subcommand; rate-limited, sanitized | v1 |
| OSC7501 | `OSC 7501;pairs ST` | Program status | Structured `idle`/`working`/`done`/`blocked`/`error` records, `clear`, bounded ids/text, feature-detection reply; see [adr/0018-program-status-and-attention.md](adr/0018-program-status-and-attention.md) and [reference/osc-7501-program-status.md](reference/osc-7501-program-status.md) | v1 |

## DCS, APC and PM

| ID | Seq | Name | Notes | Status |
|---|---|---|---|---|
| DCS-DECRQSS | `DCS $ q ... ST` | Request status string | SGR, DECSTBM, DECSCUSR, DECSCA, DECSCL, DECSLRM, DECSLPP, DECSASD, DECSSDT, DECSACE, DECSNLS | v1 |
| DCS-XTGETTCAP | `DCS + q ... ST` | Termcap query | Hex-encoded keys; bounded reply | v1 |
| DCS-DECUDK | `DCS ... \| ... ST` | User-defined keys | Keystroke injection risk | out |
| DCS-SIXEL | `DCS Ps;Ps;Ps;q ... ST` | Sixel graphics | Color introducers `#Pc` / `#Pc;Pu;Px;Py;Pz` (HLS and RGB percentages), raster attributes `"Pan;Pad;Ph;Pv`, repeat `!Pn`, CR `$`, LF `-`; 256 persistent registers (VT340 defaults); P2=1 is transparent. Decoded to RGBA and emitted through the inline-image event. DCS payload cap 1 MiB; image cap 32 MiB and 16384 px per side (RGBA therefore at most 8 Mi px); cursor span clamped to 1000x500 cells. Pan:Pad aspect is ignored. | v1 |
| APC-KITTY | `ESC _ G ... ST` | Kitty graphics protocol | Direct stream PNG/RGB/RGBA with zlib and chunks; transmit/place/delete/query. Image ids (`i`) and client image numbers (`I`, resolved to the newest image created with that number) are supported. File and shared-memory transfers are refused. 32 MiB per image; the 64 MiB store charges image/frame pixel and overhead bytes and enforces hard count caps. Animation: `a=f` full-canvas frames and `a=a` playback control (partial frames/`a=c` composition are rejected and `e=c` is not advertised). Placeholders: `U=1` virtual placements plus U+10EEEE cells with row/column/high-byte diacritics, foreground image ids and optional underline placement ids, including inheritance; their visible display pixels are bounded. | v1 |
| APC-OTHER | any other APC | Unknown application command | Consume and discard | v1 |
| PM | `ESC ^ ... ST` | Privacy message | Consume and discard | out |

## Character sets

| ID | Set | Notes | Status |
|---|---|---|---|
| CS-ASCII | G0/G1 ASCII | `ESC ( B`, `ESC ) B` | v1 |
| CS-UK | G0/G1 UK | `ESC ( A`, `ESC ) A` | v1 |
| CS-DECGRAPHICS | DEC Special Graphics | `ESC ( 0`; line-drawing range | v1 |
| CS-SS2SS3 | SS2/SS3 single shifts | | v2 |
| CS-NRCS | ISO-8859-1 / NRCS | | out |
| CS-UTF8 | UTF-8 | Always the active encoding | v1 |

## Emitted responses

The terminal writes these back to the PTY. DA1 advertises the VT400 feature set
(64;1;2;6;9;15;16;17;18;21;22;28;29) and DA2 reports `41;400;0`; the layouts are
covered by unit and esctest2 tests.

| ID | Trigger | Response |
|---|---|---|
| RESP-DA1 | `CSI c` / `ESC Z` | Primary DA |
| RESP-DA2 | `CSI > c` | Secondary DA |
| RESP-DA3 | `CSI = c` | Tertiary DA |
| RESP-DSR5 | `CSI 5 n` | `CSI 0 n` (ready) |
| RESP-DSR6 | `CSI 6 n` | `CSI row;col R` |
| RESP-DECRQM | `CSI ? Ps $ p` | `CSI ? Ps ; state $ y` |
| RESP-DECRQSS | `DCS $ q` | `DCS 1 $ r <value> ST` or `DCS 0 $ r ST` |
| RESP-XTGETTCAP | `DCS + q` | `DCS 1 + r key=value ST`, hex-encoded |
| RESP-DECRQCRA | `CSI ... * y` | `DCS Pi ! ~ xxxx ST` (16-bit cell sum) |
| RESP-XTVERSION | `CSI > q` | `DCS > \| name version ST` |
| RESP-COLOR | `OSC 10/11/12;?` | `OSC 1n;rgb:rrrr/gggg/bbbb ST` |
| RESP-PALETTE | `OSC 4;i;?` | `OSC 4;i;spec ST` |
| RESP-KBD | `CSI ? u` (kitty) | `CSI ? flags u` |
| RESP-CPR | `CSI 6 n` | Cursor position report |
| RESP-DECXCPR | `CSI ? 6 n` | Cursor position with page (always 1) |
| RESP-PROGRAM-STATUS | `OSC 7501;?` | `OSC 7501;?:states=idle,working,done,blocked,error:kinds=permission,question,auth ST` |

## Input protocols

| ID | Protocol | Notes | Status |
|---|---|---|---|
| IN-LEGACY | Legacy xterm keys | Default | v1 |
| IN-MODIFIERS | `modifyOtherKeys` | `CSI > 4 ; Ps m`; levels 1/2 emit `CSI 27;mod;code~` | v1 |
| IN-KITTY-KBD | Kitty keyboard protocol | Push/pop flags, query; flags 1/2/4/8/16 and the CSI u grammar | v1 |
| IN-MOUSE-X10 | X10 mouse | `CSI M Cb Cx Cy` | v1 |
| IN-MOUSE-SGR | SGR mouse | `CSI < b;x;y M/m` | v1 |
| IN-MOUSE-URXVT | urxvt mouse | `CSI b;x;y M` | v1 |
| IN-PASTE | Bracketed paste | `CSI 200~` / `CSI 201~` | v1 |
| IN-FOCUS | Focus in/out | `CSI I` / `CSI O` | v1 |
| IN-IME | IME commit text | Encoded as text, not keys | v1 |

### Keyboard encoding behavior

`modifyOtherKeys` (`CSI > 4 ; Ps m`) applies at level 1 only to chords the
legacy encoding cannot express, and at level 2 to modified printable keys plus
modified Enter/Tab/Escape and Ctrl+Backspace. Cursor, editing-keypad and
function keys keep the legacy modifier parameter. The code is the shifted
character, matching xterm: `Ctrl+Shift+a` sends `CSI 27;6;65~`, while `Ctrl+a`
stays `0x01` at level 1 and becomes `CSI 27;5;97~` at level 2. Unmodified
Enter/Tab/Escape/Backspace keep their legacy bytes so a shell remains usable.

The kitty keyboard protocol implements all five progressive-enhancement flags:
disambiguate (1), event types (2, press/repeat/release), alternate keys (4),
report all keys (8) and associated text (16, valid only with 8). Keys that have
a legacy final keep it (`CSI 1;mods A`, `CSI 15;mods ~`); Escape and modified
printable keys use `CSI code;mods[:event]u`, with the code always unshifted.
Kitty wins when both protocols are enabled.

Limitations: Gio reports no key-repeat event and no physical base-layout key, so
repeat events and the base-layout sub-parameter are supported by the encoder but
are not produced by the UI. The shifted sub-parameter is derived for letters and
for the shifted ASCII punctuation pairs. macOS plain and Option-composed
characters still arrive as text through `key.EditEvent`, so Alt/Option+printable
stays text rather than becoming a `modifyOtherKeys` chord; under kitty flag 8 the
matching edit is suppressed so the press is reported once, and IME commits
without a key event still pass through as text.

## Testing contract

1. `TestProtocolCoverage` parses this file and requires every `v1` ID to be in
   the registry in `vt/protocol_coverage_test.go`, mapped to existing tests. It
   also rejects registry entries for `v2`, `out` or unknown IDs.
2. A row is `v1` only when its registry entry and every named test exist; a
   missing or unregistered row is a release blocker. Grouped tests are fine.
3. New behavior discovered in the wild gets a new row and a registry entry
   before or with the code.
4. Golden fixtures live in `vt/testdata/golden/conformance/`; see
   `vt/testdata/golden/conformance/PROVENANCE.md`.
