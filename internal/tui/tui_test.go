package tui

import (
	"bytes"
	"os"
	"testing"
	"time"
)

// TestReadInputDoesNotReuseChunks pins the hand-off between the reader
// goroutine and the parser: a second read must not overwrite the buffer the
// parser has not copied yet.
func TestReadInputDoesNotReuseChunks(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	defer func() {
		close(done)
		_ = w.Close()
		_ = r.Close()
	}()
	items := make(chan []item, 8)
	quit := make(chan error, 1)
	go readInput(r, items, quit, done)

	go func() {
		_, _ = w.Write(bytes.Repeat([]byte("a"), 4096))
		_, _ = w.Write(bytes.Repeat([]byte("b"), 4096))
	}()
	// Let the reader fill its buffer a second time before the parser drains
	// the first chunk; reusing that buffer loses the first 4 KiB.
	time.Sleep(20 * time.Millisecond)

	var got []byte
	deadline := time.After(3 * time.Second)
	for len(got) < 8192 {
		select {
		case batch := <-items:
			for _, it := range batch {
				if it.kind == itemText {
					got = append(got, it.text...)
				}
			}
		case err := <-quit:
			t.Fatalf("readInput quit: %v", err)
		case <-deadline:
			t.Fatalf("got %d bytes, want 8192", len(got))
		}
	}
	want := append(bytes.Repeat([]byte("a"), 4096), bytes.Repeat([]byte("b"), 4096)...)
	if !bytes.Equal(got, want) {
		t.Fatalf("input corrupted: first mismatch at %d", firstDiff(got, want))
	}
}

func firstDiff(a, b []byte) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return i
		}
	}
	if len(a) < len(b) {
		return len(a)
	}
	return len(b)
}
