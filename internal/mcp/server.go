// Package mcp exposes the local terminal core as a Model Context Protocol
// server over stdio. It is a thin adapter: sessions, PTYs and terminal state
// stay in the core, and every tool call goes through internal/control. The
// wire protocol and lifecycle are handled by the official Go MCP SDK.
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kiltum/term/internal/control"
	"github.com/kiltum/term/internal/protocol"
)

// Server owns one MCP endpoint and the control connections it keeps alive
// between tool calls.
type Server struct {
	// ensureCore starts the per-user core if needed. Nil means the core must
	// already be running.
	ensureCore func() (string, error)

	once sync.Once
	mgr  *control.Manager

	// mu serializes get-or-attach so concurrent tool calls cannot create two
	// control connections for one session.
	mu sync.Mutex
}

// New returns a server. ensureCore is optional.
func New(ensureCore func() (string, error)) *Server {
	return &Server{ensureCore: ensureCore}
}

// Run serves MCP over stdio until the context is cancelled or stdin closes.
func (s *Server) Run(ctx context.Context) error {
	return s.RunTransport(ctx, &sdk.StdioTransport{})
}

// RunTransport serves one connection. It exists so tests can use the SDK's
// in-memory transports.
func (s *Server) RunTransport(ctx context.Context, transport sdk.Transport) error {
	srv := sdk.NewServer(&sdk.Implementation{Name: "term", Version: "1"}, nil)
	s.register(srv)
	return srv.Run(ctx, transport)
}

// Manager returns the control manager, creating it lazily.
func (s *Server) manager() *control.Manager {
	s.once.Do(func() {
		s.mgr = control.NewManager("")
	})
	return s.mgr
}

// readyCore starts the per-user core when the adapter was given a launcher.
func (s *Server) readyCore() error {
	if s.ensureCore == nil {
		return nil
	}
	_, err := s.ensureCore()
	return err
}

// sessionFor returns an attached session, attaching it on demand. A write
// request needs an input-capable role; a read request attaches as an observer
// so it never takes the keyboard from a UI window.
func (s *Server) sessionFor(ctx context.Context, sid protocol.SessionID, write bool) (*control.Session, error) {
	want := protocol.AttachObserver
	if write {
		want = protocol.AttachInput
	}
	return s.sessionForMode(ctx, sid, want)
}

// sessionForMode returns an attached session with at least the rights want
// grants. An existing connection is replaced only when it cannot satisfy the
// request (for example an observer reused for resize).
func (s *Server) sessionForMode(ctx context.Context, sid protocol.SessionID, want protocol.AttachMode) (*control.Session, error) {
	if sid == 0 {
		return nil, fmt.Errorf("session_id is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	mgr := s.manager()
	if sess, ok := mgr.Session(sid); ok {
		closed, _ := sess.Closed()
		if !closed && sess.Satisfies(want) {
			return sess, nil
		}
		_ = sess.Close()
	}
	return mgr.AttachMode(ctx, sid, want)
}

// --- helpers ---------------------------------------------------------------

func textResult(text string) (*sdk.CallToolResult, any, error) {
	return &sdk.CallToolResult{
		Content: []sdk.Content{&sdk.TextContent{Text: text}},
	}, nil, nil
}

func jsonResult(v any) (*sdk.CallToolResult, any, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return textResult(string(data))
}
