// Package version carries the build identity stamped by the linker.
//
// The Makefile sets these variables with -ldflags:
//
//	-X github.com/kiltum/term/internal/version.Version=v1.0.0
//	-X github.com/kiltum/term/internal/version.Commit=abc1234
//	-X github.com/kiltum/term/internal/version.Date=2026-11-16T...
//
// A plain `go build` leaves the defaults and reports a development build.
package version

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
)

var (
	// Version is the semantically versioned release or a development marker.
	// The Makefile always stamps it; an empty value means the binary was built
	// outside the release path (for example `go install ...@v1.2.3`), so the
	// module version from build metadata is used when available.
	Version = ""
	// Commit is the source revision the binary was built from.
	Commit = ""
	// Date is the UTC build timestamp.
	Date = ""
	// Diagnostics is "1" in a diagnostic build (make local). It is set by the
	// linker so -version names the variant that writes SIGUSR1 stack dumps.
	Diagnostics = ""
)

// String returns the one-line identity printed by term -version.
func String() string {
	ver, commit, date := identity()
	details := make([]string, 0, 4)
	if commit != "" {
		details = append(details, "commit "+commit)
	}
	if date != "" {
		details = append(details, "built "+date)
	}
	details = append(details, runtime.Version()+" "+runtime.GOOS+"/"+runtime.GOARCH)
	if Diagnostics != "" {
		details = append(details, "diag")
	}
	return fmt.Sprintf("term %s (%s)", ver, strings.Join(details, ", "))
}

// Terminal returns the version advertised in TERM_PROGRAM_VERSION. It has no
// leading "v" (the convention for terminal version variables) and uses a
// semver-shaped marker for development builds.
func Terminal() string {
	ver, _, _ := identity()
	ver = strings.TrimPrefix(ver, "v")
	ver = strings.TrimSuffix(ver, "-dirty")
	if ver == "" || ver == "dev" || (ver[0] < '0' || ver[0] > '9') {
		return "0.0.0-dev"
	}
	return ver
}

// BuildIdentity returns a diagnostic identity for the running binary: the
// release version plus the stamped commit when one is available. Two processes
// with the same BuildIdentity are running the same build. The core advertises
// this in HELLO_OK so a newer launcher can decide whether to hand off the core.
func BuildIdentity() string {
	ver := strings.TrimPrefix(Version, "v")
	if ver == "" || ver == "dev" {
		return Terminal()
	}
	if Commit != "" {
		return ver + "+" + shortRevision(Commit)
	}
	return Terminal()
}

// CompareRelease compares the numeric release prefix of two versions (for
// example "1.1.12" and "1.1.17+abc"). Build metadata after '+' and a
// pre-release suffix after '-' are ignored. It reports ok=false when either
// value has no numeric release prefix.
func CompareRelease(a, b string) (int, bool) {
	pa, oka := releaseParts(a)
	pb, okb := releaseParts(b)
	if !oka || !okb {
		return 0, false
	}
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x < y {
			return -1, true
		}
		if x > y {
			return 1, true
		}
	}
	return 0, true
}

func releaseParts(s string) ([]int, bool) {
	s = strings.TrimPrefix(s, "v")
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		s = s[:i]
	}
	if s == "" {
		return nil, false
	}
	fields := strings.Split(s, ".")
	parts := make([]int, 0, len(fields))
	for _, field := range fields {
		if field == "" {
			return nil, false
		}
		n := 0
		for i := 0; i < len(field); i++ {
			c := field[i]
			if c < '0' || c > '9' {
				return nil, false
			}
			n = n*10 + int(c-'0')
		}
		parts = append(parts, n)
	}
	return parts, true
}

func identity() (ver, commit, date string) {
	ver, commit, date = Version, Commit, Date
	// `go install ...@v1.2.3` does not go through the Makefile. The module
	// version embedded in the binary is then the release tag; local builds
	// report "(devel)" and keep the stamped/default identity.
	if ver == "" {
		if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
			ver = info.Main.Version
			for _, setting := range info.Settings {
				switch setting.Key {
				case "vcs.revision":
					if commit == "" {
						commit = shortRevision(setting.Value)
					}
				case "vcs.time":
					if date == "" {
						date = setting.Value
					}
				}
			}
		}
	}
	if ver == "" {
		ver = "dev"
	}
	return ver, commit, date
}

func shortRevision(rev string) string {
	const maxRevision = 12
	if len(rev) > maxRevision {
		return rev[:maxRevision]
	}
	return rev
}
