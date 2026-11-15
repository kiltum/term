package vt

import (
	"bytes"
	"testing"
)

func benchmarkParser(b *testing.B, input []byte) {
	b.Helper()
	s := New(120, 40)
	s.SetScrollback(0)
	s.Write([]byte("\x1b[?7l")) // disable wrap so the benchmark does not scroll
	b.SetBytes(int64(len(input)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.Write(input)
	}
}

func BenchmarkParserASCII(b *testing.B) {
	input := bytes.Repeat([]byte("the quick brown fox jumps over the lazy dog 0123456789 "), 1024)
	benchmarkParser(b, input)
}

func BenchmarkParserSGR(b *testing.B) {
	input := bytes.Repeat([]byte("\x1b[1;38;5;196mX\x1b[0m"), 4096)
	benchmarkParser(b, input)
}

func BenchmarkParserOSC(b *testing.B) {
	input := bytes.Repeat([]byte("\x1b]4;1;rgb:00/ff/00\x07"), 4096)
	benchmarkParser(b, input)
}

func BenchmarkParserUTF8(b *testing.B) {
	input := bytes.Repeat([]byte("日本語テキスト é 👨‍👩‍👧 "), 1024)
	benchmarkParser(b, input)
}

func BenchmarkParserControlHeavy(b *testing.B) {
	input := bytes.Repeat([]byte("\x1b[2J\x1b[Habc\r\n\x1b[K\x1b[1;1H"), 4096)
	benchmarkParser(b, input)
}
