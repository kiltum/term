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
