package input

import (
	"bytes"
	"strings"
	"testing"
)

func TestPasteChunksBoundFramesAndMarkers(t *testing.T) {
	data := []byte(strings.Repeat("x", 40))
	chunks := PasteChunks(data, true, 16)
	if len(chunks) < 2 {
		t.Fatalf("chunks = %d, want at least 2", len(chunks))
	}
	var joined []byte
	for i, chunk := range chunks {
		if len(chunk) > 16 {
			t.Fatalf("chunk %d is %d bytes, over 16", i, len(chunk))
		}
		if i == 0 && !bytes.HasPrefix(chunk, []byte("\x1b[200~")) {
			t.Fatalf("first chunk missing open marker: %q", chunk)
		}
		if i > 0 && bytes.Contains(chunk, []byte("\x1b[200~")) {
			t.Fatalf("chunk %d reopens paste: %q", i, chunk)
		}
		joined = append(joined, chunk...)
	}
	if !bytes.HasSuffix(joined, []byte("\x1b[201~")) {
		t.Fatal("last chunk missing close marker")
	}
	body := bytes.TrimSuffix(bytes.TrimPrefix(joined, []byte("\x1b[200~")), []byte("\x1b[201~"))
	if !bytes.Equal(body, data) {
		t.Fatalf("body = %q, want %q", body, data)
	}

	// A tiny frame that cannot hold both markers and data is raised to fit
	// one payload byte plus both markers.
	tiny := PasteChunks([]byte("abc"), true, 4)
	if len(tiny) != 2 {
		t.Fatalf("tiny chunks = %d, want 2", len(tiny))
	}
	var tinyJoined []byte
	for i, chunk := range tiny {
		if len(chunk) > 13 {
			t.Fatalf("tiny chunk %d = %d bytes", i, len(chunk))
		}
		tinyJoined = append(tinyJoined, chunk...)
	}
	tinyBody := bytes.TrimSuffix(bytes.TrimPrefix(tinyJoined, []byte("\x1b[200~")), []byte("\x1b[201~"))
	if string(tinyBody) != "abc" {
		t.Fatalf("tiny body = %q", tinyBody)
	}
}
