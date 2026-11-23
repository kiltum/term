package client

import (
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/vt"
)

// TestDrainFlushesQueuedMessages pins the graceful-close contract: a message
// queued before Drain reaches the peer even when the writer is slow, and Drain
// is safe to repeat and to call after Close.
func TestDrainFlushesQueuedMessages(t *testing.T) {
	cli, srv := net.Pipe()
	defer srv.Close()
	ready := make(chan struct{})
	got := make(chan protocol.Message, 1)
	go func() {
		r := protocol.NewReader(srv, protocol.DefaultLimits())
		w := protocol.NewWriter(srv, protocol.DefaultLimits())
		if _, err := r.ReadMessage(); err != nil {
			return
		}
		_ = w.WriteMessage(&protocol.HelloOK{
			Major: protocol.MajorVersion, Minor: protocol.MinorVersion,
			Limits: protocol.DefaultLimits(), ClientID: 1,
		})
		close(ready)
		msg, err := r.ReadMessage()
		if err == nil {
			got <- msg
		}
	}()
	c, err := NewConn(cli, protocol.Hello{ClientName: "drain", AttachMode: protocol.AttachObserver})
	if err != nil {
		t.Fatal(err)
	}
	<-ready
	if err := c.Send(&protocol.ListSessions{}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	drained := make(chan error, 1)
	go func() { drained <- c.Drain(2 * time.Second) }()
	select {
	case msg := <-got:
		if _, ok := msg.(*protocol.ListSessions); !ok {
			t.Fatalf("peer got %T, want LIST_SESSIONS", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("queued message was not flushed")
	}
	if err := <-drained; err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if err := c.Drain(time.Second); err != nil {
		t.Fatalf("second Drain: %v", err)
	}
	_ = c.Close()
	if err := c.Drain(time.Second); err != nil {
		t.Fatalf("Drain after Close: %v", err)
	}
}

// TestHandshakeReaderUsesAdvertisedLimits pins that the client read side
// enforces the MaxFrame it advertised, not the package default.
func TestHandshakeReaderUsesAdvertisedLimits(t *testing.T) {
	cli, srv := net.Pipe()
	defer srv.Close()
	go func() {
		r := protocol.NewReader(srv, protocol.DefaultLimits())
		w := protocol.NewWriter(srv, protocol.DefaultLimits())
		if _, err := r.ReadMessage(); err != nil {
			return
		}
		_ = w.WriteMessage(&protocol.HelloOK{
			Major: protocol.MajorVersion, Minor: protocol.MinorVersion,
			Limits:      protocol.DefaultLimits(),
			CoreVersion: strings.Repeat("x", 1024),
		})
	}()
	_, err := NewConn(cli, protocol.Hello{
		ClientName: "limits",
		Limits:     protocol.Limits{MaxFrame: 256},
	})
	if err == nil || !errors.Is(err, protocol.ErrFrameTooLarge) {
		t.Fatalf("oversized HELLO_OK error = %v, want ErrFrameTooLarge", err)
	}
}

// TestMirrorTableCaps pins that decoded cluster and link tables stop at the vt
// limits instead of growing with a hostile peer's ids.
func TestMirrorTableCaps(t *testing.T) {
	m := NewMirror(1, 1)
	m.AddClusters(map[uint32]string{1: "old"})

	clusters := make(map[uint32]string, protocol.MaxClusters+64)
	for i := uint32(2); i <= protocol.MaxClusters+65; i++ {
		clusters[i] = "x"
	}
	m.AddClusters(clusters)
	if got := len(m.text); got != protocol.MaxClusters {
		t.Fatalf("cluster table = %d, want cap %d", got, protocol.MaxClusters)
	}
	m.AddClusters(map[uint32]string{0: "zero", 1: "replaced"})
	if got := m.text[1]; got != "replaced" {
		t.Fatalf("existing cluster update lost: %q", got)
	}
	// A single oversized cluster is dropped rather than stored.
	fresh := NewMirror(1, 1)
	fresh.AddClusters(map[uint32]string{
		2: strings.Repeat("a", protocol.MaxClusterStringLen+1),
	})
	if _, ok := fresh.text[2]; ok {
		t.Fatal("oversized cluster was stored")
	}

	m.AddLinks(map[uint32]vt.Hyperlink{1: {URI: "https://example.com"}})
	links := make(map[uint32]vt.Hyperlink, protocol.MaxLinks+64)
	for i := uint32(2); i <= protocol.MaxLinks+65; i++ {
		links[i] = vt.Hyperlink{URI: "https://example.com"}
	}
	m.AddLinks(links)
	if got := len(m.links); got != protocol.MaxLinks {
		t.Fatalf("link table = %d, want cap %d", got, protocol.MaxLinks)
	}

	m.Reset(1, 1)
	if len(m.text) != 0 || len(m.links) != 0 || m.textBytes != 0 || m.linkBytes != 0 {
		t.Fatalf("reset kept tables: %d clusters, %d links", len(m.text), len(m.links))
	}
}

// TestMirrorHistoryBoundedByScrollback pins that shrinking scrollback drops
// cached documents instead of retaining stale pages.
func TestMirrorHistoryBoundedByScrollback(t *testing.T) {
	m := NewMirror(2, 1)
	m.SetVisible(10, [][]vt.Cell{{{Rune: 'v', Width: 1}}}, []bool{false})
	m.SetHistory(0, [][]vt.Cell{
		{{Rune: 'a', Width: 1}},
		{{Rune: 'b', Width: 1}},
		{{Rune: 'c', Width: 1}},
	}, []bool{false, false, false})
	if len(m.history) != 3 {
		t.Fatalf("history = %d rows, want 3", len(m.history))
	}
	m.SetHistory(20, [][]vt.Cell{{{Rune: 'x', Width: 1}}}, []bool{false})
	if _, ok := m.history[20]; ok {
		t.Fatal("history document beyond scrollback was stored")
	}
	m.SetScrollback(2)
	if len(m.history) != 2 {
		t.Fatalf("history after shrink = %d rows, want 2", len(m.history))
	}
	if m.ScrollbackRow(2) != nil {
		t.Fatal("document beyond the new scrollback survived")
	}
}
