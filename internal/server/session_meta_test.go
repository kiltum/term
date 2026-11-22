package server

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/core"
	"github.com/kiltum/term/internal/protocol"
)

func dialTestMeta(t *testing.T, path string) *client.Conn {
	t.Helper()
	c, err := client.Dial(path, protocol.Hello{
		ClientName: "test-meta",
		AttachMode: protocol.AttachController,
		Grid:       protocol.GridSize{Cols: 80, Rows: 24},
		CellPx:     protocol.CellSize{W: 8, H: 16},
		Features: []protocol.Feature{
			{Name: protocol.FeatureSessionMetadata, Version: 1},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// readUntil returns the first message of type T, skipping others, with a
// deadline so a missing reply fails instead of hanging.
func readUntil[T protocol.Message](t *testing.T, c *client.Conn) T {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		msg, err := c.Read()
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		if want, ok := msg.(T); ok {
			return want
		}
	}
	var zero T
	t.Fatalf("no %T reply", zero)
	return zero
}

func TestSessionMetadataTitleCWDAndPreview(t *testing.T) {
	path := shortSocket(t)
	s, err := Start(Options{
		Path:        path,
		CoreVersion: "test",
		Session: protocol.WorkerSessionConfig{
			Name: "/bin/sh",
			Args: []string{"-c", "printf '\\033]2;vim ~/src\\033\\\\\\033]7;file://localhost/tmp\\033\\\\hello\\n'; sleep 10"},
		},
		NewWorker: NewProcessWorker,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	c := dialTestMeta(t, path)
	if err := c.Send(&protocol.CreateSession{Name: "term", Grid: protocol.GridSize{Cols: 40, Rows: 10}, CellPx: protocol.CellSize{W: 8, H: 16}}); err != nil {
		t.Fatal(err)
	}
	att := readUntil[*protocol.Attached](t, c)
	pane := core.PaneID(att.PaneIDs[0])

	deadline := time.Now().Add(10 * time.Second)
	for {
		info, ok := s.Workspace().Pane(pane)
		if ok && info.Title != "" && info.CWD != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pane metadata did not arrive: %+v", info)
		}
		time.Sleep(10 * time.Millisecond)
	}

	if err := c.Send(&protocol.ListSessionMeta{Cols: 20, Rows: 6}); err != nil {
		t.Fatal(err)
	}
	list := readUntil[*protocol.SessionMetaList](t, c)
	if len(list.Sessions) != 1 {
		t.Fatalf("session metadata = %+v", list.Sessions)
	}
	meta := list.Sessions[0]
	if meta.Summary.ID != att.SessionID || meta.ActivePane != protocol.PaneID(pane) {
		t.Fatalf("metadata ids = %+v", meta)
	}
	if meta.Title != "vim ~/src" {
		t.Fatalf("title = %q", meta.Title)
	}
	if meta.CWD != "/tmp" {
		t.Fatalf("cwd = %q, want /tmp", meta.CWD)
	}
	if meta.Preview == nil || len(meta.Preview.Lines) == 0 {
		t.Fatalf("preview = %+v", meta.Preview)
	}
	if got := previewLine(meta.Preview.Lines); !strings.Contains(got, "hello") {
		t.Fatalf("preview text = %q, want hello", got)
	}
}

func previewLine(lines []protocol.CellRow) string {
	var b strings.Builder
	for _, row := range lines {
		for _, c := range row.Cells {
			if c.Width == 0 {
				continue
			}
			if c.Rune == 0 {
				b.WriteByte(' ')
				continue
			}
			b.WriteRune(c.Rune)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func TestSessionMetaRequiresFeature(t *testing.T) {
	_, path := startTestServer(t)
	c := dialTest(t, path)
	if err := c.Send(&protocol.ListSessionMeta{}); err != nil {
		t.Fatal(err)
	}
	msg, err := c.Read()
	if err != nil {
		t.Fatal(err)
	}
	perr, ok := msg.(*protocol.Error)
	if !ok || perr.Code != protocol.CodeUnsupportedFeature {
		t.Fatalf("reply = %+v, want unsupported_feature", msg)
	}
}

func TestRenameSessionBroadcast(t *testing.T) {
	_, path := startTestServer(t)
	creator := dialTestMeta(t, path)
	if err := creator.Send(&protocol.CreateSession{Name: "term"}); err != nil {
		t.Fatal(err)
	}
	att := readUntil[*protocol.Attached](t, creator)

	other := dialTestMeta(t, path)
	if err := creator.Send(&protocol.RenameSession{SessionID: att.SessionID, Name: "  auth-refactor  "}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []*client.Conn{creator, other} {
		renamed := readUntil[*protocol.SessionRenamed](t, c)
		if renamed.SessionID != att.SessionID || renamed.Name != "auth-refactor" {
			t.Fatalf("renamed = %+v", renamed)
		}
	}

	if info, ok := creatorSession(t, path, att.SessionID); !ok || info != "auth-refactor" {
		t.Fatalf("session name = %q, want auth-refactor", info)
	}
}

// creatorSession re-lists the core and returns the named session's name.
func creatorSession(t *testing.T, path string, want protocol.SessionID) (string, bool) {
	t.Helper()
	c := dialTestMeta(t, path)
	if err := c.Send(&protocol.ListSessionMeta{}); err != nil {
		t.Fatal(err)
	}
	for _, meta := range readUntil[*protocol.SessionMetaList](t, c).Sessions {
		if meta.Summary.ID == want {
			return meta.Summary.Name, true
		}
	}
	return "", false
}

func TestDisplayCWDSanitizesAfterUnescape(t *testing.T) {
	cases := map[string]string{
		"escape":   "file://localhost/%1b%5b31mPWNED%1b%5b0m",
		"newline":  "file://localhost/%0aforged",
		"bad utf8": "file://localhost/%ff",
	}
	for name, raw := range cases {
		got := displayCWD(raw)
		for _, r := range got {
			if r < 0x20 || r == 0x7f {
				t.Fatalf("%s: control rune %U in %q", name, r, got)
			}
		}
		if !utf8.ValidString(got) {
			t.Fatalf("%s: invalid UTF-8 %q", name, got)
		}
		if containsBidi(got) {
			t.Fatalf("%s: bidi formatting in %q", name, got)
		}
	}
}

func containsBidi(s string) bool {
	for _, r := range s {
		switch r {
		case 0x061c, 0x200e, 0x200f, 0x202a, 0x202b, 0x202c, 0x202d, 0x202e,
			0x2066, 0x2067, 0x2068, 0x2069:
			return true
		}
	}
	return false
}

func dialTestDelete(t *testing.T, path string) *client.Conn {
	t.Helper()
	c, err := client.Dial(path, protocol.Hello{
		ClientName: "delete-test",
		AttachMode: protocol.AttachController,
		Grid:       protocol.GridSize{Cols: 80, Rows: 24},
		CellPx:     protocol.CellSize{W: 8, H: 16},
		Features:   []protocol.Feature{{Name: protocol.FeatureSessionDelete, Version: 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestDeleteSessionForce(t *testing.T) {
	_, path := startTestServer(t)
	owner := dialTestMeta(t, path)
	if err := owner.Send(&protocol.CreateSession{Name: "stuck"}); err != nil {
		t.Fatal(err)
	}
	att := readUntil[*protocol.Attached](t, owner)

	killer := dialTestDelete(t, path)
	if err := killer.Send(&protocol.DeleteSession{SessionID: att.SessionID}); err != nil {
		t.Fatal(err)
	}
	// The owner is attached and must be told to close its window.
	closed := readUntil[*protocol.SessionClosed](t, owner)
	if closed.SessionID != att.SessionID {
		t.Fatalf("owner closed = %+v", closed)
	}
	// The requester is not attached; SESSION_CLOSED is its acknowledgement.
	ack := readUntil[*protocol.SessionClosed](t, killer)
	if ack.SessionID != att.SessionID {
		t.Fatalf("ack = %+v", ack)
	}

	if err := killer.Send(&protocol.ListSessions{}); err != nil {
		t.Fatal(err)
	}
	if list := readUntil[*protocol.SessionList](t, killer); len(list.Sessions) != 0 {
		t.Fatalf("sessions after delete = %+v", list.Sessions)
	}
}

func TestDeleteSessionRequiresFeature(t *testing.T) {
	_, path := startTestServer(t)
	owner := dialTestMeta(t, path)
	if err := owner.Send(&protocol.CreateSession{Name: "term"}); err != nil {
		t.Fatal(err)
	}
	att := readUntil[*protocol.Attached](t, owner)

	plain := dialTest(t, path)
	if err := plain.Send(&protocol.DeleteSession{SessionID: att.SessionID}); err != nil {
		t.Fatal(err)
	}
	perr := readUntil[*protocol.Error](t, plain)
	if perr.Code != protocol.CodeUnsupportedFeature {
		t.Fatalf("reply = %+v, want unsupported_feature", perr)
	}
}
