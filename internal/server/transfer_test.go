package server

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kiltum/term/internal/control"
	"github.com/kiltum/term/internal/protocol"
)

// TestFileTransferRoundTrip exercises the direct transfer path: a transfer-only
// attachment, upload into the session cwd, download back, hash verification and
// cleanup. It covers both the core handler and the control client.
func TestFileTransferRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := shortSocket(t)
	s, err := Start(Options{
		Path:        path,
		CoreVersion: "test",
		Session:     protocol.WorkerSessionConfig{Name: "/bin/sh"},
		NewWorker: func(protocol.PaneID, protocol.GridSize, protocol.CellSize, protocol.WorkerSessionConfig) (Worker, error) {
			return newScriptedWorker(), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	c := dialShared(t, path)
	if err := c.Send(&protocol.CreateSessionEx{
		Name: "files", Grid: protocol.GridSize{Cols: 80, Rows: 24},
		Config: protocol.WorkerSessionConfig{Name: "/bin/sh", Dir: dir},
	}); err != nil {
		t.Fatal(err)
	}
	att := readUntil[*protocol.Attached](t, c)
	if err := control.AttachTransfer(c, att.SessionID); err != nil {
		t.Fatal(err)
	}

	// Upload a file with a binary payload.
	src := filepath.Join(dir, "local.bin")
	payload := []byte{0, 1, 2, 'h', 'e', 'l', 'l', 'o', 0xff, 0xfe, '\n'}
	if err := os.WriteFile(src, payload, 0o640); err != nil {
		t.Fatal(err)
	}
	_, err = control.Upload(c, att.SessionID, src, "sub/uploaded.bin")
	if err == nil {
		t.Fatal("upload into a missing directory succeeded")
	}
	// The parent must exist; use a plain file name next.
	n, err := control.Upload(c, att.SessionID, src, "uploaded.bin")
	if err != nil || n != int64(len(payload)) {
		t.Fatalf("Upload = %d, %v", n, err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "uploaded.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(payload) {
		t.Fatalf("uploaded bytes = %v, want %v", got, payload)
	}
	info, err := os.Stat(filepath.Join(dir, "uploaded.bin"))
	if err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("uploaded mode = %v, %v; want 0640", info.Mode().Perm(), err)
	}

	// Download it back and verify size and content.
	dst := filepath.Join(dir, "roundtrip.bin")
	n, err = control.Download(c, att.SessionID, "uploaded.bin", dst)
	if err != nil || n != int64(len(payload)) {
		t.Fatalf("Download = %d, %v", n, err)
	}
	back, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if string(back) != string(payload) {
		t.Fatalf("downloaded bytes = %v, want %v", back, payload)
	}

	// Relative paths cannot escape the session root.
	if _, err := control.Upload(c, att.SessionID, src, "../escape.bin"); err == nil {
		t.Fatal("escaping upload succeeded")
	}
	_ = c.Close()
}

// TestTransferRejectsSymlinkEscape pins containment: a symlinked directory or
// final file inside the session root must not redirect a transfer outside it,
// in either direction.
func TestTransferRejectsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "linkdir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret"), filepath.Join(root, "linkfile")); err != nil {
		t.Fatal(err)
	}

	path := shortSocket(t)
	s, err := Start(Options{
		Path:        path,
		CoreVersion: "test",
		Session:     protocol.WorkerSessionConfig{Name: "/bin/sh"},
		NewWorker: func(protocol.PaneID, protocol.GridSize, protocol.CellSize, protocol.WorkerSessionConfig) (Worker, error) {
			return newScriptedWorker(), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	c := dialShared(t, path)
	if err := c.Send(&protocol.CreateSessionEx{
		Name: "files", Grid: protocol.GridSize{Cols: 80, Rows: 24},
		Config: protocol.WorkerSessionConfig{Name: "/bin/sh", Dir: root},
	}); err != nil {
		t.Fatal(err)
	}
	att := readUntil[*protocol.Attached](t, c)
	if err := control.AttachTransfer(c, att.SessionID); err != nil {
		t.Fatal(err)
	}

	src := filepath.Join(t.TempDir(), "payload")
	if err := os.WriteFile(src, []byte("payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Upload through a symlinked directory and onto a symlinked final file.
	if _, err := control.Upload(c, att.SessionID, src, "linkdir/evil"); err == nil {
		t.Fatal("upload through a symlinked directory succeeded")
	}
	if _, err := control.Upload(c, att.SessionID, src, "linkfile"); err == nil {
		t.Fatal("upload onto a symlinked file succeeded")
	}
	// Download through the same two shapes.
	dst := filepath.Join(t.TempDir(), "out")
	if _, err := control.Download(c, att.SessionID, "linkdir/secret", dst); err == nil {
		t.Fatal("download through a symlinked directory succeeded")
	}
	if _, err := control.Download(c, att.SessionID, "linkfile", dst); err == nil {
		t.Fatal("download of a symlinked file succeeded")
	}
	// Nothing escaped the session root.
	if _, statErr := os.Stat(filepath.Join(outside, "evil")); statErr == nil {
		t.Fatal("upload wrote outside the session root")
	}
	_ = c.Close()
}
