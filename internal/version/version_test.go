package version

import (
	"runtime"
	"strings"
	"testing"
)

func TestStringIncludesBuildIdentity(t *testing.T) {
	oldVersion, oldCommit, oldDate := Version, Commit, Date
	t.Cleanup(func() { Version, Commit, Date = oldVersion, oldCommit, oldDate })

	Version, Commit, Date = "v1.2.3", "abc1234", "2026-11-16T12:00:00Z"
	got := String()
	for _, want := range []string{"term v1.2.3", "commit abc1234", "built 2026-11-16T12:00:00Z", runtime.Version(), runtime.GOOS + "/" + runtime.GOARCH} {
		if !strings.Contains(got, want) {
			t.Fatalf("String() = %q, missing %q", got, want)
		}
	}
}

func TestStringDefaultsToDev(t *testing.T) {
	oldVersion, oldCommit, oldDate := Version, Commit, Date
	t.Cleanup(func() { Version, Commit, Date = oldVersion, oldCommit, oldDate })

	Version, Commit, Date = "dev", "", ""
	got := String()
	if !strings.HasPrefix(got, "term dev (") {
		t.Fatalf("String() = %q, want a dev identity", got)
	}
	if strings.Contains(got, "commit") || strings.Contains(got, "built") {
		t.Fatalf("String() = %q, empty metadata should be omitted", got)
	}
}

func TestShortRevision(t *testing.T) {
	if got := shortRevision("0123456789abcdef"); got != "0123456789ab" {
		t.Fatalf("shortRevision = %q", got)
	}
	if got := shortRevision("abc1234"); got != "abc1234" {
		t.Fatalf("shortRevision short = %q", got)
	}
}

func TestTerminal(t *testing.T) {
	oldVersion := Version
	t.Cleanup(func() { Version = oldVersion })

	cases := map[string]string{
		"v1.2.3":        "1.2.3",
		"1.2.3":         "1.2.3",
		"v1.0.0-rc.1":   "1.0.0-rc.1",
		"v1.0.0-dirty":  "1.0.0",
		"dev":           "0.0.0-dev",
		"feature-build": "0.0.0-dev",
	}
	for in, want := range cases {
		Version = in
		if got := Terminal(); got != want {
			t.Errorf("Terminal() with Version=%q = %q, want %q", in, got, want)
		}
	}
}

func TestBuildIdentity(t *testing.T) {
	oldVersion, oldCommit := Version, Commit
	t.Cleanup(func() { Version, Commit = oldVersion, oldCommit })

	Version, Commit = "v1.2.3", "0123456789abcdef"
	if got, want := BuildIdentity(), "1.2.3+0123456789ab"; got != want {
		t.Fatalf("BuildIdentity() = %q, want %q", got, want)
	}
	Version, Commit = "v1.2.3-dirty", "abc1234"
	if got, want := BuildIdentity(), "1.2.3-dirty+abc1234"; got != want {
		t.Fatalf("dirty BuildIdentity() = %q, want %q", got, want)
	}
	Version, Commit = "", ""
	if got := BuildIdentity(); got != "0.0.0-dev" {
		t.Fatalf("default BuildIdentity() = %q", got)
	}
}

func TestCompareRelease(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"1.1.12", "1.1.17+abc", -1},
		{"1.1.17+abc", "1.1.12", 1},
		{"v1.2.0", "1.2.0+deadbeef", 0},
		{"1.2.0-rc.1", "1.2.0", 0},
		{"1.2", "1.2.0", 0},
	}
	for _, tc := range tests {
		got, ok := CompareRelease(tc.a, tc.b)
		if !ok || got != tc.want {
			t.Errorf("CompareRelease(%q, %q) = %d, %v; want %d, true", tc.a, tc.b, got, ok, tc.want)
		}
	}
	if _, ok := CompareRelease("dev", "1.1.12"); ok {
		t.Fatal("non-numeric version parsed")
	}
}
