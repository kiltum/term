package session

import (
	"errors"
	"testing"
)

// TestWriteRejectsOversizeFrameWithoutPartialQueue pins all-or-nothing writes:
// an atomic frame larger than the queue is rejected without enqueueing bytes,
// and a multi-chunk frame that cannot fit is rejected before any chunk lands.
func TestWriteRejectsOversizeFrameWithoutPartialQueue(t *testing.T) {
	s := &Session{
		writeCh:    make(chan []byte, 2),
		writerStop: make(chan struct{}),
	}
	if err := s.Write(make([]byte, MaxWriteFrameSize+1)); !errors.Is(err, ErrWriteQueueFull) {
		t.Fatalf("oversize Write = %v, want ErrWriteQueueFull", err)
	}
	if got := s.writePending.Load(); got != 0 {
		t.Fatalf("oversize Write left %d pending bytes", got)
	}
	if len(s.writeCh) != 0 {
		t.Fatalf("oversize Write queued %d chunks", len(s.writeCh))
	}

	// Leave room for only one chunk: a two-chunk frame must be rejected whole.
	s.writeCh <- []byte("existing")
	s.writePending.Store(8)
	if err := s.Write(make([]byte, maxWriteChunk+1)); !errors.Is(err, ErrWriteQueueFull) {
		t.Fatalf("multi-chunk Write = %v, want ErrWriteQueueFull", err)
	}
	if got := s.writePending.Load(); got != 8 {
		t.Fatalf("rejected multi-chunk Write changed pending to %d, want 8", got)
	}
	if len(s.writeCh) != 1 {
		t.Fatalf("rejected multi-chunk Write queued a partial chunk: len=%d", len(s.writeCh))
	}
}
