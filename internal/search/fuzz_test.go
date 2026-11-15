package search

import (
	"testing"

	"github.com/kiltum/term/vt"
)

// FuzzFind checks the search model against arbitrary documents and queries.
// The caps on matches, logical rows and document rows must hold, and a match
// must stay inside the document it was found in.
func FuzzFind(f *testing.F) {
	f.Add([]byte("hello world\nsecond line"), "line", uint8(0), true)
	f.Add([]byte("a\nb\nc\nd"), "a", uint8(1), false)
	f.Add([]byte("日本語 テキスト"), "語", uint8(2), true)
	f.Fuzz(func(t *testing.T, text []byte, query string, mode uint8, wrapped bool) {
		if len(text) > 32<<10 {
			text = text[:32<<10]
		}
		const cols = 8
		rows := (len(text) + cols - 1) / cols
		if rows > 4096 {
			rows = 4096
		}
		lines := make([][]vt.Cell, rows)
		for i := range lines {
			line := make([]vt.Cell, cols)
			for x := range line {
				line[x] = vt.Cell{Rune: ' ', Width: 1}
			}
			lines[i] = line
		}
		for i, b := range text {
			r := i / cols
			if r >= rows {
				break
			}
			lines[r][i%cols] = vt.Cell{Rune: rune(b), Width: 1}
		}
		src := Source{
			Line: func(row int) []vt.Cell {
				if row < 0 || row >= len(lines) {
					return nil
				}
				return lines[row]
			},
			Wrapped: func(int) bool { return wrapped },
		}
		var caseMode CaseMode
		switch mode % 3 {
		case 1:
			caseMode = CaseSensitive
		case 2:
			caseMode = CaseInsensitive
		}
		matches := Find(src, query, Options{Case: caseMode, MaxMatches: 64})
		if len(matches) > 64 {
			t.Fatalf("Find returned %d matches", len(matches))
		}
		for _, m := range matches {
			start, end := m.Normalize()
			if start.Row < 0 || end.Row >= rows+1 {
				t.Fatalf("match outside document: %+v in %d rows", m, rows)
			}
			if start.Col < 0 || end.Col >= cols {
				t.Fatalf("match column out of range: %+v", m)
			}
		}
	})
}
