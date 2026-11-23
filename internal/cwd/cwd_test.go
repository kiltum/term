package cwd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPath(t *testing.T) {
	host, _ := os.Hostname()
	cases := map[string]string{
		"/tmp/src":                    "/tmp/src",
		"/tmp/../etc":                 "/etc",
		"file:///tmp/src":             "/tmp/src",
		"file://localhost/tmp/src":    "/tmp/src",
		"file://remote.invalid/tmp/x": "",
		"relative/path":               "",
		"https://example.com/x":       "",
		"":                            "",
	}
	if host != "" {
		cases["file://"+host+"/tmp/src"] = "/tmp/src"
		if short := strings.SplitN(host, ".", 2)[0]; short != "" {
			cases["file://"+short+"/tmp/src"] = "/tmp/src"
		}
	}
	for raw, want := range cases {
		if got := Path(raw); got != want {
			t.Fatalf("Path(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestPathAnyHost(t *testing.T) {
	if got := PathAnyHost("file://other.example/tmp/x"); got != "/tmp/x" {
		t.Fatalf("PathAnyHost = %q, want /tmp/x", got)
	}
	if got := Path("file://other.example/tmp/x"); got != "" {
		t.Fatalf("Path should reject a foreign host, got %q", got)
	}
	if got := PathAnyHost("https://example.com/x"); got != "" {
		t.Fatalf("PathAnyHost accepted a non-file URI: %q", got)
	}
}

func TestPathSanitizesAfterUnescape(t *testing.T) {
	for _, raw := range []string{
		"file://localhost/%1b%5b31mPWNED",
		"file://localhost/%0aforged",
		"file://localhost/%ff",
	} {
		got := Path(raw)
		if strings.ContainsRune(got, 0x1b) {
			t.Fatalf("control rune survived in %q", got)
		}
		if !filepath.IsAbs(got) && got != "" {
			t.Fatalf("path %q is not absolute", got)
		}
	}
}

func TestDisplayKeepsRemoteURI(t *testing.T) {
	if got := Display("file://remote.invalid/tmp/x"); got != "file://remote.invalid/tmp/x" {
		t.Fatalf("Display = %q", got)
	}
	if got := Display("file://localhost/tmp/x"); got != "/tmp/x" {
		t.Fatalf("Display = %q, want /tmp/x", got)
	}
}
