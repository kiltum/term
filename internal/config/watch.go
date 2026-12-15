package config

import (
	"os"
	"time"
)

// PathWatcher polls the config file the loaders would read, noticing both
// edits to the active file and the appearance of a higher-precedence path
// (the new XDG default replacing a legacy file, or a first config created
// after startup). The baseline at construction is the file's current state so
// an edit immediately after startup is still seen.
type PathWatcher struct {
	query string
	path  string
	mod   time.Time
	size  int64
	have  bool
}

// NewPathWatcher records the current config path and file state. configPath is
// the same argument passed to [ResolvePath] and the loaders.
func NewPathWatcher(configPath string) *PathWatcher {
	w := &PathWatcher{query: configPath}
	w.record(ResolvePath(configPath))
	return w
}

func (w *PathWatcher) record(path string) {
	info, err := os.Stat(path)
	if err != nil {
		w.path = path
		w.have = false
		return
	}
	w.path = path
	w.mod = info.ModTime()
	w.size = info.Size()
	w.have = true
}

// Poll reports whether the active config file changed since the previous poll
// or construction. A stat error other than not-exist is returned for logging;
// the previous baseline stays in place.
func (w *PathWatcher) Poll() (bool, error) {
	path := ResolvePath(w.query)
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			w.path = path
			w.have = false
			return false, nil
		}
		return false, err
	}
	mod, size := info.ModTime(), info.Size()
	if path == w.path && w.have && mod.Equal(w.mod) && size == w.size {
		return false, nil
	}
	w.path = path
	w.mod = mod
	w.size = size
	w.have = true
	return true, nil
}
