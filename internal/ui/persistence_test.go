package ui

import (
	"errors"
	"os"
	"testing"

	"github.com/kiltum/term/internal/session"
)

func TestCWDFromOSC7(t *testing.T) {
	cases := map[string]string{
		"file://localhost/Users/me/project": "/Users/me/project",
		"file://localhost/tmp/a%20b":        "/tmp/a b",
		"file:///tmp/plain":                 "/tmp/plain",
		"https://example.com/x":             "",
		"file://remote.invalid/tmp":         "",
		"relative/path":                     "",
		"":                                  "",
	}
	if host, err := os.Hostname(); err == nil && host != "" {
		cases["file://"+host+"/tmp/local"] = "/tmp/local"
	}
	for in, want := range cases {
		if got := cwdFromOSC7(in); got != want {
			t.Errorf("cwdFromOSC7(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCurrentDirectoryFallsBackToInitial(t *testing.T) {
	dir := t.TempDir()
	a := newTestApp()
	a.opts.InitialWorkingDirectory = dir
	if got := a.currentDirectory(); got != dir {
		t.Fatalf("currentDirectory = %q, want %q", got, dir)
	}
	if !validDirectory(dir) {
		t.Fatal("temp directory is not valid")
	}
	if validDirectory(os.TempDir() + "/definitely-not-term-state") {
		t.Fatal("missing directory considered valid")
	}
}

func TestNewPaneInheritsFocusedDirectory(t *testing.T) {
	dir := t.TempDir()
	a := testApp()
	a.cwd = dir
	var got string
	a.opts.NewSession = func(d string) (*session.Session, error) {
		got = d
		return nil, errors.New("stop")
	}
	if _, err := a.newPane(); err == nil {
		t.Fatal("newPane unexpectedly succeeded")
	}
	if got != dir {
		t.Fatalf("new pane dir = %q, want %q", got, dir)
	}
}
