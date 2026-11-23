package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/kiltum/term/internal/core"
	"github.com/kiltum/term/internal/protocol"
)

// Direct file transfer (ADR 0022). One file per connection, chunked with an
// acknowledgement per chunk. The core runs as the user, so the session cwd is
// the default root; absolute paths are allowed explicitly.
const (
	transferChunk   = 128 << 10
	transferTimeout = 30 * time.Second
)

// filePut receives an upload into the session directory. File-level failures
// are reported with FILE_ACK(Error), so the client sees the reason instead of a
// generic protocol error.
func (c *clientConn) filePut(m *protocol.FilePut) error {
	if !c.allows(protocol.FeatureFileTransfer) {
		return &protocol.Error{Code: protocol.CodeUnsupportedFeature, Message: "file-transfer was not negotiated"}
	}
	if err := c.ensureTransfer(); err != nil {
		return err
	}
	sid, _, _ := c.attachment()
	if sid == 0 || m.SessionID != sid {
		return core.ErrSessionNotFound
	}
	if m.Size > protocol.MaxTransferSize {
		return c.fileFail(m.RequestID, "file is too large")
	}
	path, err := c.s.resolveTransferPath(m.SessionID, m.Path)
	if err != nil {
		return c.fileFail(m.RequestID, err.Error())
	}
	if info, statErr := os.Lstat(path); statErr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return c.fileFail(m.RequestID, "destination is a symbolic link")
		}
		if info.IsDir() {
			return c.fileFail(m.RequestID, "destination is a directory")
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".term-upload-*")
	if err != nil {
		return c.fileFail(m.RequestID, fmt.Sprintf("create temporary file: %v", err))
	}
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}
	if err := c.send(&protocol.FileAck{RequestID: m.RequestID}); err != nil {
		cleanup()
		return errCloseConn
	}
	hash := sha256.New()
	var written uint64
	for written < m.Size {
		msg, err := c.readTransfer()
		if err != nil {
			cleanup()
			return errCloseConn
		}
		data, ok := msg.(*protocol.FileData)
		if !ok || data.RequestID != m.RequestID || data.Offset != written {
			cleanup()
			return c.fileFail(m.RequestID, "unexpected upload frame")
		}
		if len(data.Data) == 0 || written+uint64(len(data.Data)) > m.Size {
			cleanup()
			return c.fileFail(m.RequestID, "invalid chunk")
		}
		if _, err := tmp.Write(data.Data); err != nil {
			cleanup()
			return c.fileFail(m.RequestID, fmt.Sprintf("write: %v", err))
		}
		_, _ = hash.Write(data.Data)
		written += uint64(len(data.Data))
		if err := c.send(&protocol.FileAck{RequestID: m.RequestID, Offset: written}); err != nil {
			cleanup()
			return errCloseConn
		}
	}
	if subtle.ConstantTimeCompare(hash.Sum(nil), m.SHA256[:]) != 1 {
		cleanup()
		return c.fileFail(m.RequestID, "checksum mismatch")
	}
	if err := tmp.Chmod(os.FileMode(m.Mode) & 0o777); err != nil {
		cleanup()
		return c.fileFail(m.RequestID, fmt.Sprintf("chmod: %v", err))
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return c.fileFail(m.RequestID, fmt.Sprintf("close: %v", err))
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())
		return c.fileFail(m.RequestID, fmt.Sprintf("rename: %v", err))
	}
	slog.Info("core: file upload", "session", m.SessionID, "name", filepath.Base(path), "size", written)
	return c.send(&protocol.FileAck{RequestID: m.RequestID, Offset: written, Done: true})
}

// fileGet streams a file to the client. Each chunk waits for an ack, so a slow
// link cannot make the core buffer a whole file.
func (c *clientConn) fileGet(m *protocol.FileGet) error {
	if !c.allows(protocol.FeatureFileTransfer) {
		return &protocol.Error{Code: protocol.CodeUnsupportedFeature, Message: "file-transfer was not negotiated"}
	}
	if err := c.ensureTransfer(); err != nil {
		return err
	}
	sid, _, _ := c.attachment()
	if sid == 0 || m.SessionID != sid {
		return core.ErrSessionNotFound
	}
	path, err := c.s.resolveTransferPath(m.SessionID, m.Path)
	if err != nil {
		return c.fileFail(m.RequestID, err.Error())
	}
	// O_NOFOLLOW keeps a symlinked final component from redirecting the read
	// outside the session root.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return c.fileFail(m.RequestID, fmt.Sprintf("open: %v", err))
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return c.fileFail(m.RequestID, fmt.Sprintf("stat: %v", err))
	}
	if !info.Mode().IsRegular() {
		return c.fileFail(m.RequestID, "not a regular file")
	}
	if info.Size() < 0 || uint64(info.Size()) > protocol.MaxTransferSize {
		return c.fileFail(m.RequestID, "file is too large")
	}
	if err := c.send(&protocol.FileBegin{
		RequestID: m.RequestID, Size: uint64(info.Size()), Mode: uint32(info.Mode().Perm()),
	}); err != nil {
		return errCloseConn
	}
	hash := sha256.New()
	buf := make([]byte, transferChunk)
	var offset uint64
	for {
		n, rerr := f.Read(buf)
		if n > 0 {
			_, _ = hash.Write(buf[:n])
			// The writer encodes asynchronously; hand it a private copy.
			chunk := append([]byte(nil), buf[:n]...)
			if err := c.send(&protocol.FileData{RequestID: m.RequestID, Offset: offset, Data: chunk}); err != nil {
				return errCloseConn
			}
			ack, err := c.readTransferAck(m.RequestID)
			if err != nil {
				return errCloseConn
			}
			if ack.Error != "" {
				slog.Debug("core: file download aborted", "err", ack.Error)
				return errCloseConn
			}
			if ack.Offset != offset+uint64(n) {
				return c.fileFail(m.RequestID, "chunk ack mismatch")
			}
			offset += uint64(n)
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return c.fileFail(m.RequestID, fmt.Sprintf("read: %v", rerr))
		}
	}
	var sum [32]byte
	copy(sum[:], hash.Sum(nil))
	slog.Info("core: file download", "session", m.SessionID, "name", filepath.Base(path), "size", offset)
	return c.send(&protocol.FileAck{RequestID: m.RequestID, Offset: offset, Done: true, SHA256: sum})
}

// fileFail reports a file-level error and leaves the connection to the client.
func (c *clientConn) fileFail(requestID uint64, message string) error {
	_ = c.send(&protocol.FileAck{RequestID: requestID, Error: message})
	return nil
}

// readTransfer reads the next transfer-related frame, skipping session
// broadcasts that a broad attachment may deliver.
func (c *clientConn) readTransfer() (protocol.Message, error) {
	for {
		_ = c.nc.SetReadDeadline(time.Now().Add(transferTimeout))
		msg, err := c.r.ReadMessage()
		_ = c.nc.SetReadDeadline(time.Time{})
		if err != nil {
			return nil, err
		}
		switch m := msg.(type) {
		case *protocol.FileData:
			return m, nil
		case *protocol.FileAck:
			return m, nil
		case *protocol.Error:
			return nil, m
		default:
			// TOPOLOGY, PANE_*, SESSION_CLOSED and program updates are not
			// part of the transfer.
		}
	}
}

func (c *clientConn) readTransferAck(requestID uint64) (*protocol.FileAck, error) {
	for {
		msg, err := c.readTransfer()
		if err != nil {
			return nil, err
		}
		ack, ok := msg.(*protocol.FileAck)
		if !ok || ack.RequestID != requestID {
			continue
		}
		return ack, nil
	}
}

// resolveTransferPath resolves a transfer path against the session's trusted
// working directory. Relative paths cannot escape it, including through a
// symlinked directory; absolute paths are allowed (same-UID trust, explicit
// user input).
func (s *Server) resolveTransferPath(sid protocol.SessionID, raw string) (string, error) {
	if raw == "" {
		return "", errors.New("empty path")
	}
	if strings.ContainsRune(raw, 0) {
		return "", errors.New("path contains NUL")
	}
	if filepath.IsAbs(raw) {
		return filepath.Clean(raw), nil
	}
	base := s.transferRoot(core.SessionID(sid))
	if base == "" {
		return "", errors.New("session has no trusted working directory; use an absolute path")
	}
	resolvedBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		return "", fmt.Errorf("session working directory: %w", err)
	}
	joined := filepath.Clean(filepath.Join(resolvedBase, raw))
	parent := filepath.Dir(joined)
	// Resolve the target's parent so a symlinked directory inside the session
	// root cannot point the write outside it.
	resolvedParent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return "", fmt.Errorf("target directory: %w", err)
	}
	rel, err := filepath.Rel(resolvedBase, resolvedParent)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", errors.New("path escapes the session working directory")
	}
	return filepath.Join(resolvedParent, filepath.Base(joined)), nil
}

// transferRoot returns the directory a relative transfer is confined to. The
// resolved session config wins over the live cwd, which is only trusted when
// it is an absolute path. A URI or relative OSC 7 value never becomes a root.
func (s *Server) transferRoot(sid core.SessionID) string {
	if dir := s.workerConfigFor(sid).Dir; dir != "" {
		return dir
	}
	if cwd := s.sessionCWD(sid); filepath.IsAbs(cwd) {
		return cwd
	}
	return ""
}
