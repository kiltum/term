package vt

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestRepeatLastMatchesExplicitWrites compares the bulk REP path with writing
// the same character one call at a time, including the pending-wrap state via a
// trailing probe character.
func TestRepeatLastMatchesExplicitWrites(t *testing.T) {
	cases := []struct {
		name  string
		cols  int
		rows  int
		setup string
		n     int
	}{
		{"simple", 10, 3, "a", 4},
		{"wrap", 5, 3, "a", 9},
		{"autowrap-off", 5, 3, "\x1b[?7l" + "a", 9},
		{"insert-mode", 10, 2, "\x1b[4h" + "a", 5},
		{"scroll-region", 8, 4, "\x1b[2;3r\x1b[2;1H" + "a", 12},
		{"left-right-margins", 12, 3, "\x1b[?69h\x1b[3;8s\x1b[2;3H" + "a", 10},
		{"wide-overwrite", 10, 2, "\x1b[1;3H界\x1b[1;1Ha\x1b[1;2H", 4},
		{"wide-at-edge", 6, 2, "\x1b[1;5H界\x1b[1;1Ha\x1b[1;4H", 5},
		{"repeat-past-screen", 4, 2, "a", 99},
		{"insert-mode-past-screen", 6, 3, "\x1b[4h" + "a", 99},
		{"insert-scroll-region", 8, 4, "\x1b[4h\x1b[2;3r\x1b[2;1H" + "a", 12},
		{"insert-left-right-margins", 12, 3, "\x1b[4h\x1b[?69h\x1b[3;8s\x1b[2;3H" + "a", 10},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fast := newTerm(tc.cols, tc.rows)
			slow := newTerm(tc.cols, tc.rows)
			fast.write(tc.setup)
			slow.write(tc.setup)

			fast.write("\x1b[" + strconv.Itoa(tc.n) + "b")
			// REP clamps to one screenful, so the reference writes only that
			// many characters.
			emitted := min(tc.n, tc.cols*tc.rows)
			slow.write(strings.Repeat("a", emitted))
			// A following character exercises pending wrap and cursor state.
			fast.write("Z")
			slow.write("Z")

			if got, want := fast.dump(), slow.dump(); got != want {
				t.Fatalf("REP fast path differs from explicit writes\n--- fast ---\n%s\n--- slow ---\n%s", got, want)
			}
		})
	}
}

// TestRepeatLastFallsBackForClustersAndWideCells checks the non-fast paths still
// repeat the last cluster/wide character correctly.
func TestRepeatLastFallsBackForClustersAndWideCells(t *testing.T) {
	// A wide glyph is repeated as a wide glyph, not as two cells of one width.
	s := newTerm(8, 2)
	s.write("界\x1b[3b")
	if got := s.line(0); got != "界界界界" {
		t.Fatalf("wide REP line = %q, want %q", got, "界界界界")
	}

	// A precomposed emoji cluster is repeated as one cluster per cell.
	family := "👨‍👩‍👧‍👦"
	c := newTerm(8, 2)
	c.write(family + "\x1b[2b")
	if got, want := c.line(0), family+family+family; got != want {
		t.Fatalf("cluster REP line = %q, want %q", got, want)
	}

	// A base character followed by a combining mark is one grapheme cluster in
	// mode 2027, and REP repeats the whole cluster.
	m := newTerm(8, 2)
	m.write("é\x1b[3b")
	if got, want := m.line(0), "éééé"; got != want {
		t.Fatalf("combining REP line = %q, want %q", got, want)
	}
}

// TestRepeatInsertWideScreenCompletes pins the bulk insert path: with insert
// mode on, one REP used to shift a whole row per repeated cell (O(cols^2*rows)).
// On a wide screen it must finish quickly and fill the screen like the small
// reference in TestRepeatLastMatchesExplicitWrites.
func TestRepeatInsertWideScreenCompletes(t *testing.T) {
	const cols, rows = 8000, 50
	tm := newTerm(cols, rows)
	start := time.Now()
	tm.write("\x1b[4ha\x1b[999999b")
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("REP with insert mode took %v", d)
	}
	// cols*rows repetitions plus the initial 'a' fill every cell, then the
	// extra one wraps at the bottom and scrolls once: the last row has one 'a'.
	for y := 0; y < rows; y++ {
		for x, c := range tm.s.Row(y) {
			want := rune('a')
			if y == rows-1 && x > 0 {
				want = ' '
			}
			if c.Rune != want || c.Width != 1 {
				t.Fatalf("row %d cell %d = %+v, want %q", y, x, c, want)
			}
		}
	}
}

// TestRepeatWideInsertWideScreenBounded covers the non-bulk fallback: a wide
// glyph repeated in insert mode shifts a row per cell, so the work cap must
// keep one REP from going quadratic on a huge grid.
func TestRepeatWideInsertWideScreenBounded(t *testing.T) {
	tm := newTerm(8000, 100)
	tm.write("界")
	start := time.Now()
	tm.write("\x1b[4h\x1b[999999b")
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("wide REP with insert mode took %v", d)
	}
}

func BenchmarkRepeatLast(b *testing.B) {
	for i := 0; i < b.N; i++ {
		s := New(80, 24)
		s.Write([]byte("a\x1b[1900b"))
	}
}

// BenchmarkRepeatLastExplicit writes the same cells one at a time, the path
// REP used before the row fast path.
func BenchmarkRepeatLastExplicit(b *testing.B) {
	payload := []byte("a" + strings.Repeat("a", 1900))
	for i := 0; i < b.N; i++ {
		s := New(80, 24)
		s.Write(payload)
	}
}
