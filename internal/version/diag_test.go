package version

import (
	"strings"
	"testing"
)

func TestStringNamesDiagnosticBuild(t *testing.T) {
	old := Diagnostics
	Diagnostics = "1"
	t.Cleanup(func() { Diagnostics = old })
	if got := String(); !strings.Contains(got, "diag") {
		t.Fatalf("diag build = %q, want the variant marker", got)
	}
}
