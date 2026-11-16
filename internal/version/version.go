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
	"strings"
)

var (
	// Version is the semantically versioned release or a development marker.
	Version = "dev"
	// Commit is the source revision the binary was built from.
	Commit = ""
	// Date is the UTC build timestamp.
	Date = ""
)

// String returns the one-line identity printed by term -version.
func String() string {
	v := Version
	if v == "" {
		v = "dev"
	}
	details := make([]string, 0, 4)
	if Commit != "" {
		details = append(details, "commit "+Commit)
	}
	if Date != "" {
		details = append(details, "built "+Date)
	}
	details = append(details, runtime.Version()+" "+runtime.GOOS+"/"+runtime.GOARCH)
	return fmt.Sprintf("term %s (%s)", v, strings.Join(details, ", "))
}
