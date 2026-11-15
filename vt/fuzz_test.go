package vt

import (
	"testing"
)

func FuzzParser(f *testing.F) {
	seeds := [][]byte{
		[]byte("hello"),
		[]byte("\x1b[1;31mred\x1b[0m"),
		[]byte("\x1b]2;title\x07"),
		[]byte("\x1bP$qm\x1b\\"),
		[]byte("界é👨‍👩‍👧"),
		[]byte("\x1b[?1049h"),
		[]byte("\x1b[38:2::1:2:3mX"),
		{0x1b, 0x5b, 0x39, 0x39, 0x3b, 0x3a, 0x3f, 0xff, 0xfe},
	}
	for _, seed := range seeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 4096 {
			data = data[:4096]
		}

		whole := newTerm(20, 5)
		whole.writeBytes(data)

		chunked := newTerm(20, 5)
		for i := range data {
			chunked.writeBytes(data[i : i+1])
		}

		if got, want := chunked.dump(), whole.dump(); got != want {
			t.Fatalf("chunk-boundary dependence for %q", data)
		}
	})
}
