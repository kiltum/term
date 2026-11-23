package server

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/core"
	"github.com/kiltum/term/internal/proccwd"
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

func TestNewTabPrefersShellProcessCWD(t *testing.T) {
	if _, err := proccwd.Get(os.Getpid()); err != nil {
		t.Skipf("process cwd unavailable: %v", err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(wd)
	if err != nil {
		t.Fatal(err)
	}
	path := shortSocket(t)
	var mu sync.Mutex
	var dirs []string
	s, err := Start(Options{
		Path:        path,
		CoreVersion: "test",
		NewWorker: func(pid protocol.PaneID, _ protocol.GridSize, _ protocol.CellSize, cfg protocol.WorkerSessionConfig) (Worker, error) {
			mu.Lock()
			dirs = append(dirs, cfg.Dir)
			mu.Unlock()
			w := newScriptedWorker()
			w.recv <- &protocol.WorkerReady{PaneID: pid, PID: int32(os.Getpid())}
			// A lying OSC 7 value must not beat the shell process's real cwd.
			w.recv <- &protocol.WorkerEvent{
				PaneID: pid,
				Event:  protocol.PaneEvent{Kind: protocol.EventCWD, Text: "file://localhost/definitely/not/here"},
			}
			return w, nil
		},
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

	deadline := time.Now().Add(5 * time.Second)
	for {
		info, ok := s.Workspace().Pane(core.PaneID(att.PaneIDs[0]))
		if ok && info.CWD == "/definitely/not/here" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("OSC 7 state did not arrive: %+v", info)
		}
		time.Sleep(10 * time.Millisecond)
	}

	if err := c.Send(&protocol.CreateTab{SessionID: att.SessionID}); err != nil {
		t.Fatal(err)
	}
	readUntil[*protocol.Topology](t, c)

	mu.Lock()
	defer mu.Unlock()
	if len(dirs) < 2 || dirs[1] != want {
		t.Fatalf("new tab dirs = %v, want %q", dirs, want)
	}
}

func TestNewTabInheritsHostnameOSC7CWD(t *testing.T) {
	host, err := os.Hostname()
	if err != nil || host == "" {
		t.Skip("no hostname available")
	}
	path := shortSocket(t)
	var mu sync.Mutex
	var dirs []string
	s, err := Start(Options{
		Path:        path,
		CoreVersion: "test",
		NewWorker: func(pid protocol.PaneID, _ protocol.GridSize, _ protocol.CellSize, cfg protocol.WorkerSessionConfig) (Worker, error) {
			mu.Lock()
			dirs = append(dirs, cfg.Dir)
			mu.Unlock()
			w := newScriptedWorker()
			// The shell reports its cwd with a hostname-qualified OSC 7 URI,
			// the form that used to leave the core with no usable path.
			w.recv <- &protocol.WorkerEvent{
				PaneID: pid,
				Event:  protocol.PaneEvent{Kind: protocol.EventCWD, Text: "file://" + host + "/tmp"},
			}
			return w, nil
		},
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

	deadline := time.Now().Add(5 * time.Second)
	for {
		info, ok := s.Workspace().Pane(pane)
		if ok && info.CWD == "/tmp" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("hostname OSC 7 was not normalized: %+v", info)
		}
		time.Sleep(10 * time.Millisecond)
	}

	if err := c.Send(&protocol.CreateTab{SessionID: att.SessionID}); err != nil {
		t.Fatal(err)
	}
	readUntil[*protocol.Topology](t, c)

	mu.Lock()
	defer mu.Unlock()
	if len(dirs) < 2 {
		t.Fatalf("worker configs = %v, want the new tab", dirs)
	}
	if dirs[1] != "/tmp" {
		t.Fatalf("new tab dir = %q, want /tmp (all=%v)", dirs[1], dirs)
	}
}

func TestSessionMetadataTitleCWDAndPreview(t *testing.T) {
	path := shortSocket(t)
	s, err := Start(Options{
		Path:        path,
		CoreVersion: "test",
		Session: protocol.WorkerSessionConfig{
			Name: "/bin/sh",
			Args: []string{"-c", "cd /tmp && printf '\\033]2;vim ~/src\\033\\\\\\033]7;file://localhost/tmp\\033\\\\hello\\n'; sleep 10"},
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
	wantCWD, _ := filepath.EvalSymlinks("/tmp")
	if meta.CWD != wantCWD {
		t.Fatalf("cwd = %q, want %s", meta.CWD, wantCWD)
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

// TestNormalizeCWD pins OSC 7 ingestion: only a local file URI or an absolute
// path may become a filesystem root.
func TestNormalizeCWD(t *testing.T) {
	cases := map[string]string{
		"file://localhost/tmp/src": "/tmp/src",
		"file:///tmp/src":          "/tmp/src",
		"file://remote/tmp/src":    "",
		"relative/path":            "",
		"https://example.com/x":    "",
		"/absolute":                "/absolute",
		"":                         "",
	}
	for raw, want := range cases {
		if got := normalizeCWD(raw); got != want {
			t.Fatalf("normalizeCWD(%q) = %q, want %q", raw, got, want)
		}
	}
	// Unescaping must not reintroduce controls.
	if got := normalizeCWD("file://localhost/%1b%5b31m"); strings.ContainsRune(got, 0x1b) {
		t.Fatalf("control rune survived normalization: %q", got)
	}
}

// TestTransferRootPrefersSessionDir pins the trusted root: a live OSC 7 cwd
// cannot redirect a relative transfer when the session was configured with a
// directory, and a URI cwd is never a root.
func TestTransferRootPrefersSessionDir(t *testing.T) {
	root := t.TempDir()
	s := &Server{opts: Options{Session: protocol.WorkerSessionConfig{Dir: root}}}
	if got := s.transferRoot(1); got != root {
		t.Fatalf("transfer root = %q, want %q", got, root)
	}

	// With no configured dir, only an absolute live cwd is trusted.
	s2 := &Server{opts: Options{}}
	ws := core.NewWorkspace()
	s2.ws = ws
	_, pid, err := ws.CreateSession("t")
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.SetPaneCWD(pid, "/"); err != nil {
		t.Fatal(err)
	}
	if got := s2.transferRoot(1); got != "/" {
		t.Fatalf("absolute cwd root = %q, want /", got)
	}
	if err := ws.SetPaneCWD(pid, "file://localhost/tmp"); err != nil {
		t.Fatal(err)
	}
	if got := s2.transferRoot(1); got != "" {
		t.Fatalf("URI cwd became a transfer root: %q", got)
	}
}

// TestResolveTransferPathUsesNormalizedCWD pins the resolved path: a relative
// transfer under a normalized URI cwd lands in the real directory.
func TestResolveTransferPathUsesNormalizedCWD(t *testing.T) {
	dir := t.TempDir()
	s := &Server{opts: Options{}}
	ws := core.NewWorkspace()
	s.ws = ws
	_, pid, err := ws.CreateSession("t")
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.SetPaneCWD(pid, normalizeCWD("file://localhost"+dir)); err != nil {
		t.Fatal(err)
	}
	got, err := s.resolveTransferPath(1, "file.txt")
	if err != nil {
		t.Fatal(err)
	}
	resolvedDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Join(resolvedDir, "file.txt") {
		t.Fatalf("resolved = %q, want %q", got, filepath.Join(resolvedDir, "file.txt"))
	}

	// A relative cwd that is not absolute is not a trusted root either.
	if err := ws.SetPaneCWD(pid, "relative/dir"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.resolveTransferPath(1, "file.txt"); err == nil {
		t.Fatal("relative target resolved without a trusted root")
	}
}

// TestWorkerConfigWithCWDNormalized pins that a new pane inherits a real path,
// never an OSC 7 URI.
func TestWorkerConfigWithCWDNormalized(t *testing.T) {
	cfg := workerConfigWithCWD(protocol.WorkerSessionConfig{Dir: "/base"}, normalizeCWD("file://localhost/tmp/next"))
	if cfg.Dir != "/tmp/next" {
		t.Fatalf("new-pane dir = %q, want /tmp/next", cfg.Dir)
	}
	if cfg = workerConfigWithCWD(protocol.WorkerSessionConfig{Dir: "/base"}, normalizeCWD("file://remote/tmp")); cfg.Dir != "/base" {
		t.Fatalf("remote URI changed the new-pane dir: %q", cfg.Dir)
	}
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
