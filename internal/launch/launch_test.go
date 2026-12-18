package launch

import (
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/version"
)

func TestAdvertises(t *testing.T) {
	features := []protocol.Feature{{Name: protocol.FeatureCoreHandoff, Version: 1}}
	if !advertises(features, protocol.FeatureCoreHandoff) {
		t.Fatal("core-handoff should be advertised")
	}
	if advertises(features, protocol.FeatureFileTransfer) {
		t.Fatal("file-transfer was not advertised")
	}
	if advertises(nil, protocol.FeatureCoreHandoff) {
		t.Fatal("empty feature list should not advertise anything")
	}
}

func TestCoreLogTail(t *testing.T) {
	// RuntimeDir falls back to /tmp when the XDG path would exceed the Unix
	// socket limit, so use a short root instead of t.TempDir.
	dir, err := os.MkdirTemp("/tmp", "term-log-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("XDG_RUNTIME_DIR", dir)
	path := CoreLogPath()
	if path == "" {
		t.Fatal("CoreLogPath is empty")
	}
	if err := os.WriteFile(path, []byte("first\n\nterm core: transport: core already running\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := coreLogTail(); got != "term core: transport: core already running" {
		t.Fatalf("coreLogTail = %q", got)
	}
}

func TestCoreAlive(t *testing.T) {
	// Unix socket paths are short; t.TempDir under /var/folders can exceed the
	// platform limit, so keep the probe socket in the system temp directory.
	dir, err := os.MkdirTemp("/tmp", "term-launch-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "core.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	if !coreAlive(path) {
		t.Fatal("listening socket should be alive")
	}
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	if coreAlive(path) {
		t.Fatal("closed socket should not be alive")
	}
	if coreAlive(filepath.Join(dir, "missing.sock")) {
		t.Fatal("missing socket should not be alive")
	}
}

func TestCoreNeedsUpgrade(t *testing.T) {
	oldVersion, oldCommit := version.Version, version.Commit
	t.Cleanup(func() { version.Version, version.Commit = oldVersion, oldCommit })
	version.Version, version.Commit = "v1.1.17", "abcdef123456"

	hello := func(versionString string, minor uint16) *protocol.HelloOK {
		return &protocol.HelloOK{CoreVersion: versionString, Minor: minor}
	}
	tests := []struct {
		name string
		ok   *protocol.HelloOK
		want bool
	}{
		{"same build", hello(version.BuildIdentity(), protocol.MinorVersion), false},
		{"older patch core", hello("1.1.12", protocol.MinorVersion), true},
		{"newer core", hello("1.1.18+123456789abc", protocol.MinorVersion), false},
		{"legacy same release", hello("1.1.17", protocol.MinorVersion), true},
		{"other stamped build of same release", hello("1.1.17+999999999999", protocol.MinorVersion), false},
		{"older protocol minor", hello("1.1.17", protocol.MinorVersion-1), true},
		{"newer protocol minor", hello("1.1.12", protocol.MinorVersion+1), false},
	}
	for _, tc := range tests {
		if got := coreNeedsUpgrade(tc.ok); got != tc.want {
			t.Errorf("%s: coreNeedsUpgrade = %v, want %v", tc.name, got, tc.want)
		}
	}
}
