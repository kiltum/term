package render

import (
	"bytes"
	"testing"

	"github.com/kiltum/term/vt"
)

func BenchmarkDrawFull(b *testing.B) {
	s := vt.New(120, 40)
	line := bytes.Repeat([]byte("\x1b[38;5;196mhello \x1b[0mworld "), 8)
	for y := 0; y < 40; y++ {
		s.Write(line)
	}

	r, err := New(28)
	if err != nil {
		b.Fatal(err)
	}
	cw, ch := r.CellSize()
	r.Resize(120*cw, 40*ch)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.Draw(s, vt.Damage{Full: true}, View{CursorOn: true})
	}
}

func BenchmarkDrawDamage(b *testing.B) {
	s := vt.New(120, 40)
	s.Write(bytes.Repeat([]byte("hello world "), 400))

	r, err := New(28)
	if err != nil {
		b.Fatal(err)
	}
	cw, ch := r.CellSize()
	r.Resize(120*cw, 40*ch)
	r.Draw(s, vt.Damage{Full: true}, View{CursorOn: true})

	damage := vt.Damage{Rows: []int{0, 1, 2, 3, 4}}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.Draw(s, damage, View{CursorOn: true})
	}
}
