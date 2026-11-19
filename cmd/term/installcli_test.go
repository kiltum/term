package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestChooseCLIDir(t *testing.T) {
	if got, err := chooseCLIDir("/opt/bin", false, "/home/u"); err != nil || got != "/opt/bin" {
		t.Fatalf("explicit dir = %q, %v", got, err)
	}
	if got, err := chooseCLIDir("", true, "/home/u"); err != nil || got != "/usr/local/bin" {
		t.Fatalf("writable /usr/local/bin = %q, %v", got, err)
	}
	if got, err := chooseCLIDir("", false, "/home/u"); err != nil || got != "/home/u/.local/bin" {
		t.Fatalf("home fallback = %q, %v", got, err)
	}
	if _, err := chooseCLIDir("", false, ""); err == nil {
		t.Fatal("no home and no dir was accepted")
	}
}

func TestInTranslocation(t *testing.T) {
	if !inTranslocation("/private/var/folders/x/AppTranslocation/ABC/d/term.app/Contents/MacOS") {
		t.Fatal("translocated path not detected")
	}
	if inTranslocation("/Applications/term.app/Contents/MacOS") {
		t.Fatal("normal application path flagged")
	}
}

func TestPathContainsDir(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/opt/bin/")
	if !pathContainsDir("/opt/bin") {
		t.Fatal("/opt/bin not found on PATH")
	}
	if pathContainsDir("/nowhere") {
		t.Fatal("/nowhere reported on PATH")
	}
}

// TestInstallAndUninstallLinks covers the link lifecycle: create, idempotent
// re-run, refusal to clobber a foreign link, --force replacement, and an
// uninstall that only removes links into this bundle.
func TestInstallAndUninstallLinks(t *testing.T) {
	bundle := t.TempDir()
	for _, name := range cliLinkNames {
		writeFile(t, filepath.Join(bundle, name))
	}
	dir := t.TempDir()

	res, err := installCLILinks(bundle, dir, false)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	if len(res.Installed) != len(cliLinkNames) {
		t.Fatalf("installed = %v", res.Installed)
	}
	for _, name := range cliLinkNames {
		dest := filepath.Join(dir, name)
		if linkTarget(dir, dest) != filepath.Join(bundle, name) {
			t.Fatalf("%s does not point into the bundle", dest)
		}
	}

	res, err = installCLILinks(bundle, dir, false)
	if err != nil {
		t.Fatalf("second install: %v", err)
	}
	if len(res.Existing) != len(cliLinkNames) || len(res.Installed) != 0 {
		t.Fatalf("second install = %+v", res)
	}

	// A foreign link is refused, then replaced with --force.
	foreign := filepath.Join(dir, "term")
	if err := os.Remove(foreign); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/tmp/elsewhere", foreign); err != nil {
		t.Fatal(err)
	}
	if _, err := installCLILinks(bundle, dir, false); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("foreign link accepted without --force: %v", err)
	}
	if _, err := installCLILinks(bundle, dir, true); err != nil {
		t.Fatalf("force install: %v", err)
	}

	removed, skipped, err := uninstallCLILinks(bundle, dir)
	if err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	if len(removed) != len(cliLinkNames) || len(skipped) != 0 {
		t.Fatalf("uninstall removed=%v skipped=%v", removed, skipped)
	}

	// A link elsewhere is left alone.
	if err := os.Symlink("/tmp/elsewhere", foreign); err != nil {
		t.Fatal(err)
	}
	removed, skipped, err = uninstallCLILinks(bundle, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 0 || len(skipped) != 1 {
		t.Fatalf("foreign link uninstall removed=%v skipped=%v", removed, skipped)
	}
}

// TestInstallLinksRefusesRegularFile pins the rule that install never
// overwrites a real file, even with --force.
func TestInstallLinksRefusesRegularFile(t *testing.T) {
	bundle := t.TempDir()
	for _, name := range cliLinkNames {
		writeFile(t, filepath.Join(bundle, name))
	}
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "term"))
	if _, err := installCLILinks(bundle, dir, true); err == nil || !strings.Contains(err.Error(), "not a symlink") {
		t.Fatalf("regular file was accepted: %v", err)
	}
}
