package themes

import "testing"

// FuzzSniffContent exercises every third-party theme parser with arbitrary
// bytes. Theme files are untrusted input; a panic, an unbounded allocation or
// an exponential shared-reference walk is a bug.
func FuzzSniffContent(f *testing.F) {
	seeds := [][]byte{
		[]byte("background #101010\nforeground #e0e0e0\ncursor #ffffff\npalette 1=#cd0000\n"),
		[]byte("[colors]\nbackground = \"#101010\"\nforeground = \"#e0e0e0\"\n"),
		[]byte("background: '#101010'\nforeground: '#e0e0e0'\n"),
		[]byte(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict></dict></plist>`),
		[]byte("bplist00"),
		[]byte(""),
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(_ *testing.T, data []byte) {
		if len(data) > 64<<10 {
			data = data[:64<<10]
		}
		// Exercise the sniffer (which dispatches on content and name) and the
		// binary-plist reader directly, since arbitrary bytes can claim to be
		// one without sniffing as one.
		_, _ = sniffContent(data, "fuzz")
		_, _ = sniffContent(data, "fuzz.terminal")
		_, _ = parseBplist(data)
		_, _ = nsColorFromArchive(data)
	})
}
