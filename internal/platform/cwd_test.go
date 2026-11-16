package platform

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestProcessCWD(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("process cwd is not implemented on this platform")
	}
	want, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	got, err := ProcessCWD(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	want, _ = filepath.EvalSymlinks(want)
	got, _ = filepath.EvalSymlinks(got)
	if got != want {
		t.Fatalf("ProcessCWD = %q, want %q", got, want)
	}
	if _, err := ProcessCWD(0); err == nil {
		t.Fatal("ProcessCWD(0) succeeded")
	}
}
