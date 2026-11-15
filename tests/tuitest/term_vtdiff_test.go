package tuitest

// Differential testing of the term repository's VT core against the emulator
// this harness uses (tuios.dev/vt, via internal/emu).
//
// The esctest2 suite says whether the core does what xterm does; this test says
// whether it agrees with an independently written emulator on the same bytes.
// The two answer different questions: a shared misreading of the spec passes
// esctest2 twice, and a legitimate xterm extension can make this test disagree
// without being a bug. Treat a failure here as a prompt to check xterm/DEC STD
// 070 and decide which side is right, then fix the core or add the case to
// referenceBugs with the reasoning.
//
// The curated corpus runs by default. The randomized sweep is opt-in because
// it explores sequences with no agreed answer:
//
//	TERM_VTDIFF_ITER=2000 go test -run TestVTRandomized .
//
// The reference emulator is only fed output; terminal query replies are not
// compared because the two intentionally advertise different feature strings
// (DA1/DA2, XTVERSION, XTGETTCAP).

import (
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/Gaurav-Gosain/tuitest/internal/emu"
	"github.com/kiltum/term/vt"
)

// compareStyles also compares colors and attributes. It is off by default:
// the reference emulator applies the current colors to erased cells
// inconsistently (xterm's ClearCells always does), so style disagreement is
// usually about the reference, not the core. Turn it on when investigating:
//
//	TERM_VTDIFF_STYLE=1 go test -run TestVTAgreement .
var compareStyles = os.Getenv("TERM_VTDIFF_STYLE") != ""

const (
	vtDiffCols = 80
	vtDiffRows = 24
	// chunking the input exercises parser resume behavior; both emulators get
	// the same chunk boundaries.
	vtDiffChunk = 7
)

type vtDiff struct {
	cursor struct {
		X, Y    int
		Visible bool
	}
	alt  bool
	grid [][]Cell
}

// dumpReference feeds input to the harness emulator and snapshots the grid.
func dumpReference(input []byte, cols, rows int) vtDiff {
	e := emu.New(cols, rows)
	for off := 0; off < len(input); off += vtDiffChunk {
		end := min(off+vtDiffChunk, len(input))
		_, _ = e.Write(input[off:end])
	}
	return snapshot(func(col, row int) Cell { return toCell(e.CellAt(col, row)) },
		cols, rows, func() (int, int, bool) { return e.Cursor() },
		func() bool {
			m := e.Modes()
			return m[modeAltScreenBare] || m[modeAltScreen] || m[modeAltScreenSaveCursor]
		})
}

// dumpTerm feeds input to the repository's VT core and snapshots the grid.
func dumpTerm(input []byte, cols, rows int) vtDiff {
	s := vt.New(cols, rows)
	for off := 0; off < len(input); off += vtDiffChunk {
		end := min(off+vtDiffChunk, len(input))
		_ = s.Write(input[off:end])
	}
	return snapshot(func(col, row int) Cell {
		return termToCell(s, s.CellAt(col, row))
	}, cols, rows, func() (int, int, bool) {
		c := s.Cursor()
		return c.X, c.Y, c.Visible
	}, func() bool { return s.Modes().AlternateScreen })
}

func snapshot(cellAt func(col, row int) Cell, cols, rows int,
	cursor func() (int, int, bool), alt func() bool,
) vtDiff {
	var d vtDiff
	d.grid = make([][]Cell, rows)
	for row := 0; row < rows; row++ {
		line := make([]Cell, cols)
		for col := 0; col < cols; col++ {
			line[col] = cellAt(col, row)
		}
		d.grid[row] = line
	}
	d.cursor.X, d.cursor.Y, d.cursor.Visible = cursor()
	d.alt = alt()
	return d
}

// termToCell converts a vt.Cell into the harness's Cell type so both sides can
// be compared (and diffed) with the same encoding.
func termToCell(s *vt.Screen, c vt.Cell) Cell {
	if c.Width == 0 {
		// Continuation column of a wide rune: no content, as the harness
		// represents it.
		return Cell{}
	}
	content := s.CellText(c)
	if content == "" {
		content = " "
	}
	var first rune = ' '
	for _, r := range content {
		first = r
		break
	}
	out := Cell{Rune: first, Content: content, Width: int(c.Width)}
	out.Fg = termColor(c.FG)
	out.Bg = termColor(c.BG)
	out.Bold = c.Attr&vt.AttrBold != 0
	out.Faint = c.Attr&vt.AttrFaint != 0
	out.Italic = c.Attr&vt.AttrItalic != 0
	out.Underline = c.Attr&vt.AttrUnderline != 0
	out.Reverse = c.Attr&vt.AttrReverse != 0
	out.Strikethrough = c.Attr&vt.AttrStrike != 0
	out.Blink = c.Attr&vt.AttrBlink != 0
	out.Conceal = c.Attr&vt.AttrConceal != 0
	return out
}

func termColor(c vt.Color) Color {
	switch c.Mode {
	case vt.ColorIndexed:
		return Color{Kind: ColorIndexed, Index: c.Index()}
	case vt.ColorRGB:
		return Color{Kind: ColorRGB, R: c.R, G: c.G, B: c.B}
	default:
		return Color{Kind: ColorDefault}
	}
}

// compareVT reports where the two screens differ. It returns a human-readable
// diff and whether anything differed.
func compareVT(ref, got vtDiff) (string, bool) {
	var b strings.Builder
	fail := false
	if ref.cursor != got.cursor {
		fmt.Fprintf(&b, "cursor: reference %+v, term %+v\n", ref.cursor, got.cursor)
		fail = true
	}
	if ref.alt != got.alt {
		fmt.Fprintf(&b, "alt screen: reference %v, term %v\n", ref.alt, got.alt)
		fail = true
	}
	const maxReport = 8
	n := 0
	rows := min(len(ref.grid), len(got.grid))
	for row := 0; row < rows; row++ {
		cols := min(len(ref.grid[row]), len(got.grid[row]))
		for col := 0; col < cols; col++ {
			r, g := ref.grid[row][col], got.grid[row][col]
			same := r.Content == g.Content && r.Width == g.Width
			if compareStyles {
				same = same && cellAttrs(r) == cellAttrs(g)
			}
			if same {
				continue
			}
			fail = true
			n++
			if n <= maxReport {
				fmt.Fprintf(&b, "cell (%d,%d): reference %q [%s] w=%d, term %q [%s] w=%d\n",
					col, row, r.Content, cellAttrs(r), r.Width,
					g.Content, cellAttrs(g), g.Width)
			}
		}
	}
	if n > maxReport {
		fmt.Fprintf(&b, "...and %d further cell differences\n", n-maxReport)
	}
	return b.String(), fail
}

// vtCorpus is the default, committed corpus. Each script must produce the same
// screen in both emulators; add a case only after checking the behavior against
// xterm or DEC STD 070.
var vtCorpus = map[string]string{
	"plain text":          "hello world\r\nsecond line",
	"long line wraps":     strings.Repeat("0123456789", 12),
	"cr lf bs tab":        "abc\r\ndef\b\bX\tY\tZ",
	"cursor motion":       "\x1b[10;20H\x1b[3A\x1b[2B\x1b[5C\x1b[4D\x1b[2;3H",
	"cha hpa vpa":         "\x1b[5Gx\x1b[42`y\x1b[4dz\x1b[2eq",
	"erase display":       "0123456789\nabcdefghij\nABCDEFGHIJ\x1b[2;4H\x1b[0J",
	"erase above":         "0123456789\nabcdefghij\nABCDEFGHIJ\x1b[2;4H\x1b[1J",
	"erase line modes":    "0123456789\x1b[1;4H\x1b[0K\x1b[5C\x1b[1K\x1b[2K",
	"erase chars":         "0123456789\x1b[1;3H\x1b[4X",
	"sgr attributes":      "\x1b[1;2;3;4;5;7;8;9mA\x1b[0mB\x1b[22;23;24;25;27;28;29mC",
	"sgr colors":          "\x1b[31;42mA\x1b[91;102mB\x1b[38;5;196;48;5;21mC\x1b[38;2;1;2;3;48;2;250;251;252mD\x1b[0mE",
	"sgr underline":       "\x1b[4mA\x1b[21mB\x1b[4:3mC\x1b[0mD",
	"wide and combining":  "你好 é 世界",
	"insert delete chars": "abcdefghij\x1b[1;4H\x1b[3@\x1b[1;2H\x1b[4P",
	"insert delete lines": "a\r\nb\r\nc\r\nd\r\ne\x1b[2;1H\x1b[2L\x1b[4;1H\x1b[1M",
	"insert mode":         "abcdef\x1b[1;2H\x1b[4hXY\x1b[4lZ",
	"index reverse index": "a\r\nb\r\nc\x1b[1;1H\x1bD\x1bM",
	"scroll up down":      "1\r\n2\r\n3\r\n4\x1b[2S\x1b[1T",
	"scroll region":       "1\r\n2\r\n3\r\n4\r\n5\x1b[2;4r\x1b[4;1H\nX\x1b[2;1H\x1bM",
	"origin mode":         "1\r\n2\r\n3\r\n4\r\n5\x1b[2;4r\x1b[?6h\x1b[1;1HX\x1b[?6l\x1b[5;5HY",
	"autowrap off":        strings.Repeat("x", 100) + "\x1b[?7l" + strings.Repeat("y", 100),
	"tab stops":           "a\tb\tc\x1b[3g\t\x1b[1;1H\x1b[3I\x1b[2Z",
	"repeat":              "ab\x1b[5b",
	"alt screen":          "main\x1b[?1049hALT\x1b[2;2Hsecond\x1b[?1049lX",
	"alt 47":              "main\x1b[?47hALT\x1b[?47lX",
	"save restore cursor": "\x1b[5;7H\x1b[sABC\x1b[uX\x1b7\x1b[2;2HY\x1b8Z",
	"decsc nm":            "abc\x1b[?5hXY\x1b[?5lZ",
	"dec graphics":        "\x1b(0lqk\x1b(Bx",
	"nul and del":         "a\x00b\x7fc",
	"decaln":              "\x1b#8",
	"ris":                 "junk\x1bcafter",
}

func TestVTAgreement(t *testing.T) {
	for name, script := range vtCorpus {
		t.Run(name, func(t *testing.T) {
			input := []byte(script)
			ref := dumpReference(input, vtDiffCols, vtDiffRows)
			got := dumpTerm(input, vtDiffCols, vtDiffRows)
			if diff, bad := compareVT(ref, got); bad {
				t.Fatalf("screens disagree\ninput: %q\n%s", script, diff)
			}
		})
	}
}

// randomScript builds a deterministic script from a small VT grammar. It is
// deliberately not a fuzzer: the point is readable, reproducible scripts that
// cover interactions, with the seed printed on failure.
func randomScript(r *rand.Rand, n int) []byte {
	var b strings.Builder
	text := []string{"a", "Z", "0", " ", "你", "好", "é", "é", "世"}
	seqs := []func(){
		func() { fmt.Fprintf(&b, "\x1b[%d;%dH", r.Intn(vtDiffRows)+1, r.Intn(vtDiffCols)+1) },
		func() { fmt.Fprintf(&b, "\x1b[%dA", r.Intn(5)) },
		func() { fmt.Fprintf(&b, "\x1b[%dB", r.Intn(5)) },
		func() { fmt.Fprintf(&b, "\x1b[%dC", r.Intn(8)) },
		func() { fmt.Fprintf(&b, "\x1b[%dD", r.Intn(8)) },
		func() { fmt.Fprintf(&b, "\x1b[%dG", r.Intn(vtDiffCols)+1) },
		func() { fmt.Fprintf(&b, "\x1b[%dd", r.Intn(vtDiffRows)+1) },
		func() { fmt.Fprintf(&b, "\x1b[%dJ", r.Intn(3)) },
		func() { fmt.Fprintf(&b, "\x1b[%dK", r.Intn(3)) },
		func() { fmt.Fprintf(&b, "\x1b[%dX", r.Intn(6)) },
		func() { fmt.Fprintf(&b, "\x1b[%d@", r.Intn(4)) },
		func() { fmt.Fprintf(&b, "\x1b[%dP", r.Intn(4)) },
		func() { fmt.Fprintf(&b, "\x1b[%dL", r.Intn(3)) },
		func() { fmt.Fprintf(&b, "\x1b[%dM", r.Intn(3)) },
		func() { fmt.Fprintf(&b, "\x1b[%dS", r.Intn(3)) },
		func() { fmt.Fprintf(&b, "\x1b[%dT", r.Intn(3)) },
		func() { fmt.Fprintf(&b, "\x1b[%d;%dr", r.Intn(vtDiffRows)+1, r.Intn(vtDiffRows)+1) },
		func() { fmt.Fprintf(&b, "\x1b[%dm", r.Intn(10)) },
		func() { fmt.Fprintf(&b, "\x1b[%dm", 30+r.Intn(8)) },
		func() { fmt.Fprintf(&b, "\x1b[%dm", 40+r.Intn(8)) },
		func() { fmt.Fprintf(&b, "\x1b[%dm", 90+r.Intn(8)) },
		func() { fmt.Fprintf(&b, "\x1b[%dm", 100+r.Intn(8)) },
		func() { fmt.Fprintf(&b, "\x1b[38;5;%dm", r.Intn(256)) },
		func() {
			fmt.Fprintf(&b, "\x1b[48;2;%d;%d;%dm", r.Intn(256), r.Intn(256), r.Intn(256))
		},
		func() { b.WriteString("\x1b[0m") },
		func() { b.WriteString("\x1b[?7h") },
		func() { b.WriteString("\x1b[?7l") },
		func() { b.WriteString("\x1b[?6h") },
		func() { b.WriteString("\x1b[?6l") },
		// Clear on entry: the reference drops the alternate buffer on
		// switch, while this core (like xterm) retains it across mode 47
		// and 1049. That difference is xterm-correct in this core and is
		// covered by esctest2's alt-buffer tests; clearing keeps the
		// random sweep comparing state both sides agree on.
		func() { b.WriteString("\x1b[?1049h\x1b[2J") },
		func() { b.WriteString("\x1b[?1049l") },
		func() { b.WriteString("\x1b[?47h\x1b[2J") },
		func() { b.WriteString("\x1b[?47l") },
		func() { b.WriteString("\x1b[4h") },
		func() { b.WriteString("\x1b[4l") },
		func() { b.WriteString("\x1b7") },
		func() { b.WriteString("\x1b8") },
		func() { b.WriteString("\x1bD") },
		func() { b.WriteString("\x1bM") },
		func() { b.WriteString("\x1bE") },
		func() { b.WriteString("\r") },
		func() { b.WriteString("\n") },
		func() { b.WriteString("\b") },
		func() { b.WriteString("\t") },
	}
	for i := 0; i < n; i++ {
		if r.Intn(3) == 0 {
			b.WriteString(text[r.Intn(len(text))])
			continue
		}
		seqs[r.Intn(len(seqs))]()
	}
	return []byte(b.String())
}

// diffFailed reports whether the two emulators disagree on input.
func diffFailed(input []byte) (string, bool) {
	ref := dumpReference(input, vtDiffCols, vtDiffRows)
	got := dumpTerm(input, vtDiffCols, vtDiffRows)
	return compareVT(ref, got)
}

// scriptTokens splits a script into escape sequences, control bytes and complete
// runes so the minimizer never creates malformed UTF-8 or half an escape.
func scriptTokens(s string) []string {
	var out []string
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			j := i + 1
			if j < len(s) && s[j] == '[' {
				j++
				for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
					j++
				}
				if j < len(s) {
					j++
				}
			} else if j < len(s) {
				j++
			}
			out = append(out, s[i:j])
			i = j
			continue
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		if size < 1 {
			size = 1
		}
		out = append(out, s[i:i+size])
		i += size
	}
	return out
}

func joinTokens(parts []string) string {
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p)
	}
	return b.String()
}

// minimize greedily removes tokens while the disagreement persists, then trims
// escape parameters. It is only run on failure, and makes the report a handful
// of bytes instead of a random 80-sequence script.
func minimize(input []byte) string {
	toks := scriptTokens(string(input))
	for changed := true; changed; {
		changed = false
		for i := 0; i < len(toks); i++ {
			cand := append(append([]string{}, toks[:i]...), toks[i+1:]...)
			if _, bad := diffFailed([]byte(joinTokens(cand))); bad {
				toks = cand
				changed = true
				i--
			}
		}
	}
	return joinTokens(toks)
}

// knownReferenceBugs lists divergences that come from the reference emulator,
// not the core. Each one was checked against xterm (or its source) and
// esctest2; the core's behavior is the xterm-compatible one. They are skipped
// by the randomized sweep so a new class is not buried under the known ones.
var referenceBugs = []struct {
	name  string
	match func(script string) bool
}{
	{
		// xterm tracks one alternate-screen flag: resetting any of 47,
		// 1047 or 1049 returns to the primary screen.
		name: "alternate-screen mode cross-exit",
		match: func(s string) bool {
			return strings.Contains(s, "\x1b[?1049h") && (strings.Contains(s, "\x1b[?47l") || strings.Contains(s, "\x1b[?1047l")) ||
				strings.Contains(s, "\x1b[?47h") && strings.Contains(s, "\x1b[?1049l")
		},
	},
	{
		// Mode 1049 clears the alternate screen even when it is already
		// active (xterm calls ClearScreen after ToAlternate); the
		// reference keeps the contents.
		name: "alternate screen entered twice",
		match: func(s string) bool {
			n := 0
			for _, seq := range []string{"\x1b[?47h", "\x1b[?1047h", "\x1b[?1049h"} {
				n += strings.Count(s, seq)
			}
			return n >= 2
		},
	},
	{
		// The scroll margins are global to the terminal, not per screen;
		// the reference loses them when the alternate buffer is active.
		name: "alternate screen and the scroll margins",
		match: func(s string) bool {
			return hasScrollRegion(s) && (strings.Contains(s, "\x1b[?47h") ||
				strings.Contains(s, "\x1b[?1047h") || strings.Contains(s, "\x1b[?1049h"))
		},
	},
	{
		// esctest2: DCH works outside the top/bottom margin, ICH does
		// not begin there.
		name: "ICH/DCH and the vertical margins",
		match: func(s string) bool {
			return hasScrollRegion(s) && hasCSI(s, "P@")
		},
	},
	{
		// esctest2: IL/DL are no-ops when the cursor is outside the
		// scroll region.
		name: "IL/DL outside the scroll region",
		match: func(s string) bool {
			return hasScrollRegion(s) && hasCSI(s, "LM")
		},
	},
	{
		// Insert mode inserts a character (ICH) at the cursor, which
		// xterm allows outside the vertical margins.
		name: "insert mode and the vertical margins",
		match: func(s string) bool {
			return hasScrollRegion(s) && strings.Contains(s, "\x1b[4h")
		},
	},
	{
		// xterm's IL/DL move the cursor to the left margin and clear the
		// last-column flag (DeleteLine/InsertLine call set_cur_col and
		// ResetWrap); the reference leaves the column alone.
		name:  "IL/DL and the cursor column",
		match: func(s string) bool { return hasCSI(s, "LM") },
	},
	{
		// xterm sets its last-column flag even while autowrap is off, so
		// re-enabling DECAWM makes the next glyph wrap. The reference
		// loses the flag when wrap is off.
		name: "pending wrap while autowrap is off",
		match: func(s string) bool {
			return strings.Contains(s, "\x1b[?7l") && strings.Contains(s, "\x1b[?7h")
		},
	},
	{
		// DECSC saves the last-column (pending-wrap) flag and DECRC
		// restores it (xterm's SavedCursor.wrap_flag).
		name: "DECSC/DECRC and the pending-wrap flag",
		match: func(s string) bool {
			return strings.Contains(s, "\x1b7") && strings.Contains(s, "\x1b8")
		},
	},
	{
		// xterm stores a combining mark with no base as a one-cell
		// grapheme; the reference drops it when the cell was never
		// written.
		name:  "standalone combining mark on an untouched cell",
		match: onlyCombiningMarks,
	},
	{
		// xterm homes the cursor to the top margin when DECOM is set.
		name: "DECOM cursor homing",
		match: func(s string) bool {
			return hasScrollRegion(s) && strings.Contains(s, "\x1b[?6h")
		},
	},
	{
		// xterm scrolls only the margins; the reference scrolls the
		// full screen for SU/SD/RI on some cursor positions.
		name: "SU/SD/RI and the margins",
		match: func(s string) bool {
			return hasScrollRegion(s) && (hasCSI(s, "ST") ||
				strings.Contains(s, "\x1bM") || strings.Contains(s, "\x1bD"))
		},
	},
}

// onlyCombiningMarks reports whether a script writes nothing but combining
// marks (and whitespace/controls).
func onlyCombiningMarks(s string) bool {
	found := false
	for len(s) > 0 {
		if s[0] == 0x1b {
			_, size := 2, 1
			if len(s) > 1 && s[1] == '[' {
				j := 2
				for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
					j++
				}
				if j < len(s) {
					j++
				}
				size = j
			}
			s = s[size:]
			continue
		}
		r, size := utf8.DecodeRuneInString(s)
		if size < 1 {
			size = 1
		}
		s = s[size:]
		if r < 0x80 {
			if unicode.IsSpace(r) || r < 0x20 || r == 0x7f {
				continue
			}
			return false
		}
		if !unicode.IsMark(r) {
			return false
		}
		found = true
	}
	return found
}

// hasScrollRegion reports whether the script sets the top/bottom margins.
func hasScrollRegion(s string) bool { return hasCSI(s, "r") }

// hasCSI reports whether s contains a CSI sequence whose final byte is one of
// finals.
func hasCSI(s string, finals string) bool {
	for i := 0; i+2 < len(s); i++ {
		if s[i] != 0x1b || s[i+1] != '[' {
			continue
		}
		j := i + 2
		for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
			j++
		}
		if j < len(s) && strings.ContainsRune(finals, rune(s[j])) {
			return true
		}
	}
	return false
}

// knownReferenceBug names the known reference divergence a minimized script
// falls into, if any.
func knownReferenceBug(script string) (string, bool) {
	for _, bug := range referenceBugs {
		if bug.match(script) {
			return bug.name, true
		}
	}
	return "", false
}

func TestVTRandomized(t *testing.T) {
	iter, _ := strconv.Atoi(os.Getenv("TERM_VTDIFF_ITER"))
	if iter <= 0 {
		t.Skip("set TERM_VTDIFF_ITER to run the randomized differential sweep")
	}
	skipped := 0
	for i := 0; i < iter; i++ {
		seed := int64(i)
		r := rand.New(rand.NewSource(seed))
		input := randomScript(r, 80)
		if _, bad := diffFailed(input); !bad {
			continue
		}
		min := minimize(input)
		if name, known := knownReferenceBug(min); known {
			skipped++
			t.Logf("seed %d: known reference divergence (%s): %q", seed, name, min)
			continue
		}
		minDiff, _ := diffFailed([]byte(min))
		t.Fatalf("seed %d\ninput: %q\nminimized: %q\n%s", seed, input, min, minDiff)
	}
	if skipped > 0 {
		t.Logf("%d/%d seeds hit known reference divergences", skipped, iter)
	}
}
