package main

import (
	"log/slog"
	"sync"
	"time"

	"github.com/kiltum/term/internal/platform"
	"github.com/kiltum/term/internal/state"
)

// runtimeState coalesces window geometry and working-directory updates into the
// user state file. Writes happen off the UI thread, at most a few per second.
type runtimeState struct {
	mu    sync.Mutex
	st    state.State
	path  string
	dirty chan struct{}
}

func loadRuntimeState() *runtimeState {
	r := &runtimeState{
		path:  state.DefaultPath(),
		dirty: make(chan struct{}, 1),
	}
	if r.path != "" {
		if st, err := state.Load(r.path); err == nil {
			r.st = st
		} else {
			slog.Debug("state load", "err", err)
		}
	}
	go r.saveLoop()
	return r
}

func (r *runtimeState) saveLoop() {
	for range r.dirty {
		// Coalesce bursts (focus changes, move + resize) into one write.
		time.Sleep(250 * time.Millisecond)
		r.mu.Lock()
		st := r.st
		r.mu.Unlock()
		if r.path == "" {
			continue
		}
		if err := state.Save(r.path, st); err != nil {
			slog.Debug("state save", "err", err)
		}
	}
}

// flush writes the current snapshot synchronously. It is used on orderly exit
// so a change made inside the debounce window is not lost.
func (r *runtimeState) flush() {
	if r.path == "" {
		return
	}
	r.mu.Lock()
	st := r.st
	r.mu.Unlock()
	if err := state.Save(r.path, st); err != nil {
		slog.Debug("state flush", "err", err)
	}
}

func (r *runtimeState) markDirty() {
	select {
	case r.dirty <- struct{}{}:
	default:
	}
}

func (r *runtimeState) lastDirectory() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.st.LastDirectory
}

func (r *runtimeState) initialFrame() *platform.Frame {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.st.Window == nil || !r.st.Window.Valid() {
		return nil
	}
	return &platform.Frame{
		X: r.st.Window.X, Y: r.st.Window.Y,
		Width: r.st.Window.Width, Height: r.st.Window.Height,
	}
}

func (r *runtimeState) setDirectory(dir string) {
	if dir == "" {
		return
	}
	r.mu.Lock()
	if r.st.LastDirectory == dir {
		r.mu.Unlock()
		return
	}
	r.st.LastDirectory = dir
	r.mu.Unlock()
	r.markDirty()
}

func (r *runtimeState) setWindowFrame(frame platform.Frame) {
	if !frame.Valid() {
		return
	}
	r.mu.Lock()
	cur := r.st.Window
	if cur != nil && cur.X == frame.X && cur.Y == frame.Y && cur.Width == frame.Width && cur.Height == frame.Height {
		r.mu.Unlock()
		return
	}
	r.st.Window = &state.Window{
		X: frame.X, Y: frame.Y, Width: frame.Width, Height: frame.Height,
	}
	r.mu.Unlock()
	r.markDirty()
}
