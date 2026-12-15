package control

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kiltum/term/internal/input"
	"github.com/kiltum/term/vt"
)

func TestSendKeysShiftAndKitty(t *testing.T) {
	cases := map[string]string{
		"shift+1":     "!",
		"shift+minus": "_",
		"shift+equal": "+",
		"shift+a":     "A",
	}
	for spec, want := range cases {
		got, err := encodeKeySpec(spec, vt.Modes{})
		if err != nil {
			t.Fatalf("%s: %v", spec, err)
		}
		if string(got) != want {
			t.Fatalf("%s = %q, want %q", spec, got, want)
		}
	}
	got, err := encodeKeySpec("a", vt.Modes{KittyKeyboardFlags: input.KittyReportAllKeys})
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "\x1b[97u" {
		t.Fatalf("kitty report-all-keys a = %q, want CSI 97u", got)
	}
}

func TestCanceledCreateDoesNotStartSession(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "term-ctl-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "core.sock")
	_, _ = startCore(t, path)
	mgr := NewManager(path)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := mgr.Create(ctx, CreateRequest{Name: "canceled", Command: "true"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Create error = %v, want context.Canceled", err)
	}
	sessions, err := mgr.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 0 {
		t.Fatalf("canceled Create left sessions: %+v", sessions)
	}
}
