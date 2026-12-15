// Package clientipc is the same-user control endpoint a GUI process exposes so
// a `term attach` running inside one of its panes can replace that window's
// session instead of opening a new window (ADR 0023).
package clientipc

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/transport"
)

// Request asks one window to display another session. SourceSession and
// SourcePane identify the pane whose command made the request.
type Request struct {
	SourceSession protocol.SessionID `json:"source_session"`
	SourcePane    protocol.PaneID    `json:"source_pane"`
	// SourceCore is the socket path of the core that created the source pane.
	SourceCore string `json:"source_core"`
	Target     Target `json:"target"`
	ReadOnly   bool   `json:"read_only,omitempty"`
	Destroy    bool   `json:"destroy,omitempty"`
}

// Target is the session a window should attach to. Remote targets carry the
// ssh parameters the CLI would otherwise use for a new window.
type Target struct {
	Session protocol.SessionID `json:"session"`
	Remote  bool               `json:"remote,omitempty"`
	Host    string             `json:"host,omitempty"`
	Port    int                `json:"port,omitempty"`
	Term    string             `json:"term,omitempty"`
	Config  string             `json:"config,omitempty"`
	SSHArgs []string           `json:"ssh_args,omitempty"`
	SSHEnv  []string           `json:"env,omitempty"`
}

// Response statuses.
const (
	StatusOK      = "ok"
	StatusNotMine = "not-mine"
	StatusError   = "error"
)

// Response is the answer to one request.
type Response struct {
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

// Server accepts requests for one GUI process.
// ipcTimeout bounds one attach request end to end, including a remote ssh
// login that may wait up to five minutes for a password or OTP prompt.
const ipcTimeout = 7 * time.Minute

// Server is the per-process in-window attach endpoint.
type Server struct {
	ln net.Listener

	mu    sync.Mutex
	conns map[net.Conn]bool
}

// Listen starts the endpoint and serves requests with handler.
func Listen(handler func(Request) Response) (*Server, error) {
	path, err := socketPath()
	if err != nil {
		return nil, err
	}
	ln, err := transport.Listen(path)
	if err != nil {
		return nil, err
	}
	s := &Server{ln: ln, conns: make(map[net.Conn]bool)}
	go s.serve(handler)
	return s, nil
}

// Close stops the endpoint. It does not wait for a handler that is still
// dialing a slow ssh target; its connection deadline bounds the wait.
func (s *Server) Close() {
	if s == nil {
		return
	}
	_ = s.ln.Close()
	s.mu.Lock()
	for c := range s.conns {
		_ = c.Close()
	}
	s.mu.Unlock()
}

func (s *Server) serve(handler func(Request) Response) {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.conns[conn] = true
		s.mu.Unlock()
		go func() {
			defer func() {
				s.mu.Lock()
				delete(s.conns, conn)
				s.mu.Unlock()
				_ = conn.Close()
			}()
			handle(conn, handler)
		}()
	}
}

func handle(conn net.Conn, handler func(Request) Response) {
	if unix, ok := conn.(*net.UnixConn); ok {
		if err := transport.CheckPeer(unix); err != nil {
			return
		}
	}
	_ = conn.SetDeadline(time.Now().Add(ipcTimeout))
	dec := json.NewDecoder(io.LimitReader(conn, 64<<10))
	var req Request
	if err := dec.Decode(&req); err != nil {
		return
	}
	resp := handler(req)
	_ = json.NewEncoder(conn).Encode(resp)
}

func socketPath() (string, error) {
	dir, err := transport.RuntimeDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, fmt.Sprintf("c%d.sock", os.Getpid()))
	if len(path) <= 100 {
		return path, nil
	}
	dir = filepath.Join("/tmp", fmt.Sprintf("term-%d", os.Getuid()))
	if err := transport.EnsurePrivateDir(dir); err != nil {
		return "", err
	}
	path = filepath.Join(dir, fmt.Sprintf("c%d.sock", os.Getpid()))
	if len(path) > 100 {
		return "", fmt.Errorf("clientipc: socket path %q is too long", path)
	}
	return path, nil
}

// Try asks every live GUI process on this machine whether it displays the
// source pane. It reports claimed=true when a window accepted the request or
// returned an error. Unreachable sockets are ignored.
func Try(req Request) (Response, bool) {
	dir, err := transport.RuntimeDir()
	if err != nil {
		return Response{}, false
	}
	// RuntimeDir can fall back to a shorter path for long XDG directories;
	// listeners use the same fallback, so scan it as well.
	dirs := []string{dir}
	if fallback := filepath.Join("/tmp", fmt.Sprintf("term-%d", os.Getuid())); fallback != dir {
		if err := transport.EnsurePrivateDir(fallback); err == nil {
			dirs = append(dirs, fallback)
		}
	}
	var paths []string
	for _, d := range dirs {
		found, _ := filepath.Glob(filepath.Join(d, "c*.sock"))
		paths = append(paths, found...)
	}
	for _, path := range paths {
		conn, err := net.DialTimeout("unix", path, 300*time.Millisecond)
		if err != nil {
			continue
		}
		_ = conn.SetDeadline(time.Now().Add(ipcTimeout))
		err = json.NewEncoder(conn).Encode(req)
		var resp Response
		if err == nil {
			err = json.NewDecoder(io.LimitReader(conn, 4<<10)).Decode(&resp)
		}
		_ = conn.Close()
		if err != nil {
			continue
		}
		if resp.Status == StatusOK || resp.Status == StatusError {
			return resp, true
		}
	}
	return Response{}, false
}

// Check validates a request received from the socket. It rejects zero source
// ids, which cannot name a pane.
func (r Request) Check() error {
	if r.SourceSession == 0 || r.SourcePane == 0 {
		return errors.New("clientipc: source session and pane are required")
	}
	return nil
}
