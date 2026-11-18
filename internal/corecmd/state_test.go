package corecmd

import (
	"testing"

	"github.com/kiltum/term/internal/state"
)

func TestLastWorkingDirectory(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path := state.DefaultPath()
	if path == "" {
		t.Fatal("state path is empty")
	}
	if err := state.Save(path, state.State{LastDirectory: "/tmp"}); err != nil {
		t.Fatalf("save state: %v", err)
	}
	if got := lastWorkingDirectory(); got != "/tmp" {
		t.Fatalf("lastWorkingDirectory = %q, want /tmp", got)
	}
}
