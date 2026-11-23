package proccwd

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestGet(t *testing.T) {
	got, err := Get(os.Getpid())
	if errors.Is(err, ErrUnsupported) {
		t.Skip("process cwd is not supported on this build")
	}
	if err != nil {
		if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
			t.Fatal(err)
		}
		t.Skipf("process cwd error on %s: %v", runtime.GOOS, err)
	}
	want, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	want, _ = filepath.EvalSymlinks(want)
	got, _ = filepath.EvalSymlinks(got)
	if got != want {
		t.Fatalf("Get = %q, want %q", got, want)
	}
	if _, err := Get(0); err == nil {
		t.Fatal("Get(0) succeeded")
	}
}
