package remote

import (
	"bufio"
	"bytes"
	"os"
	"testing"
	"time"
)

// TestStreamSetDeadline pins deadline delegation to the ssh pipes so a bounded
// control attach cannot hang on a wedged remote core.
func TestStreamSetDeadline(t *testing.T) {
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stdoutW.Close() }()
	defer func() { _ = stdoutR.Close() }()
	s := &stream{r: bufio.NewReader(stdoutR), stdout: stdoutR}
	if err := s.SetDeadline(time.Now().Add(20 * time.Millisecond)); err != nil {
		t.Fatalf("SetDeadline: %v", err)
	}
	if _, err := s.Read(make([]byte, 1)); err == nil {
		t.Fatal("read after a past deadline did not time out")
	}
	if err := s.SetDeadline(time.Time{}); err != nil {
		t.Fatalf("clear deadline: %v", err)
	}
}

// TestStreamWritesLargeFrameInChunks pins that a frame larger than one chunk
// makes progress on a slow link instead of being killed as a wedged write.
func TestStreamWritesLargeFrameInChunks(t *testing.T) {
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = inW.Close() }()
	defer func() { _ = inR.Close() }()
	s := &stream{w: inW}

	const total = 100 << 10 // four 32 KiB chunks
	payload := bytes.Repeat([]byte("x"), total)
	read := make(chan int, 1)
	go func() {
		buf := make([]byte, 4096)
		n := 0
		for n < total {
			got, err := inR.Read(buf)
			n += got
			if err != nil {
				break
			}
			// Slow enough that no single chunk fits instantly, still far
			// below the 5 s per-chunk stall timer.
			time.Sleep(time.Millisecond)
		}
		read <- n
	}()

	n, err := s.Write(payload)
	if err != nil || n != total {
		t.Fatalf("Write = %d, %v; want %d", n, err, total)
	}
	select {
	case got := <-read:
		if got != total {
			t.Fatalf("reader got %d bytes, want %d", got, total)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reader did not drain the written frame")
	}
}
