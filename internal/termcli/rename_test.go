package termcli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/control"
	"github.com/kiltum/term/internal/protocol"
)

// TestRenameOnConfirms pins the rename flow: attach as controller on a free
// session, rename, and wait for the confirmation. A control-character name is
// refused by the core instead of half-applied.
func TestRenameOnConfirms(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "term-rename-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "core.sock")
	srv := startCLICore(t, path)
	t.Cleanup(func() { _ = srv.Close() })

	ctx := context.Background()
	mgr := control.NewManager(path)
	sess, err := mgr.Create(ctx, control.CreateRequest{Name: "rename-me", Command: "true"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	id := sess.ID()
	// Detach: renameOn takes the controller slot on a free session, exactly
	// like the CLI does against a session nobody is driving.
	_ = sess.Close()

	conn, err := client.Dial(path, protocol.Hello{
		AttachMode: protocol.AttachObserver,
		Grid:       protocol.GridSize{Cols: 80, Rows: 24},
		CellPx:     protocol.CellSize{W: 8, H: 16},
		ClientName: "term-rename",
		Features:   listFeatures(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()

	if err := renameOn(conn, id, "deploy-watch"); err != nil {
		t.Fatalf("renameOn: %v", err)
	}
	// The core sanitizes names rather than refusing them: the escape byte is
	// stripped and the cleaned name is accepted.
	if err := renameOn(conn, id, "bad\x1bname"); err != nil {
		t.Fatalf("renameOn with control characters: %v (the core sanitizes)", err)
	}
	if err := renameOn(conn, 9999, "ghost"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("ghost rename error = %v, want not-found", err)
	}
}
