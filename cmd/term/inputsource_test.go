package main

import (
	"testing"

	"github.com/kiltum/term/internal/platform"
)

// TestInputSourceCommand pins the command against the host: it prints the
// layout where the platform has one and fails cleanly where it does not.
func TestInputSourceCommand(t *testing.T) {
	err := runInputSource(nil)
	if _, _, ok := platform.CurrentInputSource(); ok {
		if err != nil {
			t.Fatalf("input-source failed on a host with input sources: %v", err)
		}
		return
	}
	if err == nil {
		t.Fatal("input-source succeeded without input sources")
	}
}
