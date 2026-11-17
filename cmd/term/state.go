package main

import (
	"log/slog"

	"github.com/kiltum/term/internal/state"
)

// lastWorkingDirectory returns the persisted working directory used to seed a
// new session. A missing or malformed state file is ignored.
func lastWorkingDirectory() string {
	path := state.DefaultPath()
	if path == "" {
		return ""
	}
	st, err := state.Load(path)
	if err != nil {
		slog.Debug("state load", "err", err)
		return ""
	}
	return st.LastDirectory
}
