// Package cwd converts OSC 7 working-directory reports into local filesystem
// paths. It is shared by the core (transfer root, new panes) and the client
// (new window inherits the focused pane's directory).
package cwd

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/kiltum/term/internal/policy"
)

// maxRunes bounds a reported path before it becomes filesystem state.
const maxRunes = 4096

// Path returns an absolute local path from an OSC 7 report, or "" when the
// report is not a usable local path. Accepted forms are a plain absolute path
// and file://<local-host>/<path> (empty host, localhost, or this machine's
// hostname). A URI naming another host is metadata only and never becomes a
// directory for a local process or transfer.
func Path(raw string) string { return path(raw, false) }

// PathAnyHost is Path for a client attached to a remote core: the reported
// hostname names the core's machine, so any file URI host is accepted. The
// caller must only use it where the resulting path is interpreted by that core.
func PathAnyHost(raw string) string { return path(raw, true) }

func path(raw string, anyHost bool) string {
	raw = policy.SanitizeText(raw, maxRunes)
	if raw == "" {
		return ""
	}
	if filepath.IsAbs(raw) {
		return filepath.Clean(raw)
	}
	rest, ok := strings.CutPrefix(raw, "file://")
	if !ok {
		return ""
	}
	host, path, ok := strings.Cut(rest, "/")
	if !ok || (!anyHost && !localHost(host)) {
		return ""
	}
	path = "/" + path
	if unescaped, err := url.PathUnescape(path); err == nil {
		path = unescaped
	}
	// Unescaping happens after the first sanitize pass, so %1b/%0a/%ff could
	// reintroduce controls or invalid UTF-8. Sanitize again before use.
	path = policy.SanitizeText(path, maxRunes)
	if !filepath.IsAbs(path) {
		return ""
	}
	return filepath.Clean(path)
}

// Display returns the string to show for an OSC 7 report: the local path when
// one exists, otherwise the sanitized original value (for example a URI that
// names a remote host).
func Display(raw string) string {
	if path := Path(raw); path != "" {
		return path
	}
	return policy.SanitizeText(raw, maxRunes)
}

// localHost reports whether an OSC 7 host names this machine. Shells commonly
// emit "localhost", the empty host, the short hostname, or a dotted hostname.
func localHost(host string) bool {
	if host == "" || strings.EqualFold(host, "localhost") {
		return true
	}
	name, err := os.Hostname()
	if err != nil || name == "" {
		return false
	}
	want := baseHost(host)
	for _, candidate := range []string{name, baseHost(name)} {
		if strings.EqualFold(want, candidate) {
			return true
		}
	}
	return false
}

func baseHost(name string) string {
	name = strings.TrimSuffix(name, ".")
	if i := strings.IndexByte(name, '.'); i >= 0 {
		name = name[:i]
	}
	return name
}
