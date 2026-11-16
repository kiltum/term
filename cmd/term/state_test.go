package main

import (
	"path/filepath"
	"testing"

	"github.com/kiltum/term/internal/platform"
	"github.com/kiltum/term/internal/state"
)

func TestRuntimeStateFlush(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	r := &runtimeState{path: path, dirty: make(chan struct{}, 1)}
	r.setDirectory("/tmp")
	r.setWindowFrame(platform.Frame{X: 10, Y: 20, Width: 1000, Height: 700})
	r.flush()

	st, err := state.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.LastDirectory != "/tmp" {
		t.Fatalf("last dir = %q", st.LastDirectory)
	}
	if st.Window == nil || st.Window.X != 10 || st.Window.Height != 700 {
		t.Fatalf("window = %+v", st.Window)
	}
	if got := r.initialFrame(); got == nil || got.Width != 1000 {
		t.Fatalf("initialFrame = %+v", got)
	}
}
