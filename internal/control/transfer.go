package control

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/protocol"
)

// Direct file transfer (ADR 0022). The caller supplies an attached connection
// (AttachTransfer) so the same code works over a local socket and an SSH
// tunnel.

const transferRequestID = 1

// AttachTransfer joins a session with a transfer-only attachment: the core
// authorizes the session and the cwd without sending pane snapshots or damage.
func AttachTransfer(conn *client.Conn, sid protocol.SessionID) error {
	if conn.Supports(protocol.FeatureFileTransfer) == 0 {
		return errors.New("control: core does not support file transfer")
	}
	conn.SetDeadline(time.Now().Add(attachTimeout))
	if err := conn.Send(&protocol.Attach{SessionID: sid, Mode: protocol.AttachTransfer}); err != nil {
		return fmt.Errorf("control: transfer attach: %w", err)
	}
	if _, _, err := waitAttached(conn, sid); err != nil {
		return err
	}
	conn.SetDeadline(time.Time{})
	return nil
}

// Upload copies a local regular file to path on the session's host.
func Upload(conn *client.Conn, sid protocol.SessionID, localPath, remotePath string) (int64, error) {
	f, err := os.Open(localPath)
	if err != nil {
		return 0, fmt.Errorf("control: open %s: %w", localPath, err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return 0, fmt.Errorf("control: stat %s: %w", localPath, err)
	}
	if !info.Mode().IsRegular() {
		return 0, fmt.Errorf("control: %s is not a regular file", localPath)
	}
	if info.Size() < 0 || uint64(info.Size()) > protocol.MaxTransferSize {
		return 0, fmt.Errorf("control: %s is too large", localPath)
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return 0, fmt.Errorf("control: hash %s: %w", localPath, err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return 0, fmt.Errorf("control: rewind %s: %w", localPath, err)
	}
	var sum [32]byte
	copy(sum[:], hash.Sum(nil))

	if err := conn.Send(&protocol.FilePut{
		RequestID: transferRequestID, SessionID: sid, Path: remotePath,
		Mode: uint32(info.Mode().Perm()), Size: uint64(info.Size()), SHA256: sum,
	}); err != nil {
		return 0, fmt.Errorf("control: file put: %w", err)
	}
	if err := expectAck(conn, 0); err != nil {
		return 0, err
	}

	buf := make([]byte, 128<<10)
	var offset uint64
	for {
		n, rerr := f.Read(buf)
		if n > 0 {
			chunk := append([]byte(nil), buf[:n]...)
			if err := conn.Send(&protocol.FileData{
				RequestID: transferRequestID, Offset: offset, Data: chunk,
			}); err != nil {
				return int64(offset), fmt.Errorf("control: upload chunk: %w", err)
			}
			offset += uint64(n)
			if err := expectAck(conn, offset); err != nil {
				return int64(offset), err
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return int64(offset), fmt.Errorf("control: read %s: %w", localPath, rerr)
		}
	}
	if err := expectDone(conn); err != nil {
		return int64(offset), err
	}
	return int64(offset), nil
}

// Download copies path from the session's host to localPath atomically.
func Download(conn *client.Conn, sid protocol.SessionID, remotePath, localPath string) (int64, error) {
	if err := conn.Send(&protocol.FileGet{RequestID: transferRequestID, SessionID: sid, Path: remotePath}); err != nil {
		return 0, fmt.Errorf("control: file get: %w", err)
	}
	begin, err := expectBegin(conn)
	if err != nil {
		return 0, err
	}
	if begin.Size > protocol.MaxTransferSize {
		return 0, fmt.Errorf("control: download size %d exceeds the %d byte transfer cap", begin.Size, protocol.MaxTransferSize)
	}
	dir := filepath.Dir(localPath)
	tmp, err := os.CreateTemp(dir, ".term-download-*")
	if err != nil {
		return 0, fmt.Errorf("control: create temporary file: %w", err)
	}
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}
	hash := sha256.New()
	var offset uint64
	for {
		msg, err := readTransfer(conn)
		if err != nil {
			cleanup()
			return int64(offset), err
		}
		switch m := msg.(type) {
		case *protocol.FileData:
			if m.RequestID != transferRequestID || m.Offset != offset {
				cleanup()
				return int64(offset), errors.New("control: download chunk mismatch")
			}
			if uint64(len(m.Data)) > begin.Size-offset {
				cleanup()
				return int64(offset), fmt.Errorf("control: download chunk at %d with %d bytes exceeds declared size %d", offset, len(m.Data), begin.Size)
			}
			if _, err := tmp.Write(m.Data); err != nil {
				cleanup()
				return int64(offset), fmt.Errorf("control: write: %w", err)
			}
			_, _ = hash.Write(m.Data)
			offset += uint64(len(m.Data))
			if err := conn.Send(&protocol.FileAck{RequestID: transferRequestID, Offset: offset}); err != nil {
				cleanup()
				return int64(offset), fmt.Errorf("control: download ack: %w", err)
			}
		case *protocol.Error:
			cleanup()
			return int64(offset), fmt.Errorf("control: download: %s", m.Message)
		case *protocol.FileAck:
			if m.RequestID != transferRequestID {
				continue
			}
			if m.Error != "" {
				cleanup()
				return int64(offset), fmt.Errorf("control: download: %s", m.Error)
			}
			if !m.Done {
				continue
			}
			if offset != begin.Size || offset != m.Offset {
				cleanup()
				return int64(offset), fmt.Errorf("control: download size %d, want %d", offset, begin.Size)
			}
			if subtle.ConstantTimeCompare(hash.Sum(nil), m.SHA256[:]) != 1 {
				cleanup()
				return int64(offset), errors.New("control: download checksum mismatch")
			}
			if err := tmp.Chmod(os.FileMode(begin.Mode) & 0o777); err != nil {
				cleanup()
				return int64(offset), fmt.Errorf("control: chmod: %w", err)
			}
			if err := tmp.Close(); err != nil {
				cleanup()
				return int64(offset), fmt.Errorf("control: close: %w", err)
			}
			if err := os.Rename(tmp.Name(), localPath); err != nil {
				_ = os.Remove(tmp.Name())
				return int64(offset), fmt.Errorf("control: rename: %w", err)
			}
			return int64(offset), nil
		}
	}
}

func expectAck(conn *client.Conn, want uint64) error {
	for {
		msg, err := readTransfer(conn)
		if err != nil {
			return err
		}
		if pe, ok := msg.(*protocol.Error); ok {
			return fmt.Errorf("control: transfer: %s", pe.Message)
		}
		ack, ok := msg.(*protocol.FileAck)
		if !ok || ack.RequestID != transferRequestID {
			continue
		}
		if ack.Error != "" {
			return fmt.Errorf("control: transfer: %s", ack.Error)
		}
		if ack.Offset != want {
			return fmt.Errorf("control: ack offset %d, want %d", ack.Offset, want)
		}
		return nil
	}
}

func expectDone(conn *client.Conn) error {
	for {
		msg, err := readTransfer(conn)
		if err != nil {
			return err
		}
		if pe, ok := msg.(*protocol.Error); ok {
			return fmt.Errorf("control: transfer: %s", pe.Message)
		}
		ack, ok := msg.(*protocol.FileAck)
		if !ok || ack.RequestID != transferRequestID {
			continue
		}
		if ack.Error != "" {
			return fmt.Errorf("control: transfer: %s", ack.Error)
		}
		if !ack.Done {
			continue
		}
		return nil
	}
}

func expectBegin(conn *client.Conn) (*protocol.FileBegin, error) {
	for {
		msg, err := readTransfer(conn)
		if err != nil {
			return nil, err
		}
		switch m := msg.(type) {
		case *protocol.Error:
			return nil, fmt.Errorf("control: transfer: %s", m.Message)
		case *protocol.FileBegin:
			if m.RequestID == transferRequestID {
				return m, nil
			}
		case *protocol.FileAck:
			if m.RequestID == transferRequestID && m.Error != "" {
				return nil, fmt.Errorf("control: transfer: %s", m.Error)
			}
		}
	}
}

func readTransfer(conn *client.Conn) (protocol.Message, error) {
	for {
		conn.SetDeadline(time.Now().Add(2 * time.Minute))
		msg, err := conn.Read()
		conn.SetDeadline(time.Time{})
		if err != nil {
			return nil, fmt.Errorf("control: transfer read: %w", err)
		}
		switch msg.(type) {
		case *protocol.FileBegin, *protocol.FileData, *protocol.FileAck:
			return msg, nil
		case *protocol.Error:
			return msg, nil
		default:
			// Session broadcasts are not part of the transfer.
		}
	}
}

// Upload attaches a transfer connection to sid and copies localPath to
// remotePath on the core's host.
func (m *Manager) Upload(ctx context.Context, sid protocol.SessionID, localPath, remotePath string) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	conn, err := m.dialTransfer(ctx, sid)
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return 0, err
	}
	defer func() { _ = conn.Close() }()
	stop := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-stop:
		}
	}()
	defer close(stop)
	n, err := Upload(conn, sid, localPath, remotePath)
	if ctx.Err() != nil {
		return n, ctx.Err()
	}
	return n, err
}

// Download attaches a transfer connection to sid and copies remotePath to
// localPath.
func (m *Manager) Download(ctx context.Context, sid protocol.SessionID, remotePath, localPath string) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	conn, err := m.dialTransfer(ctx, sid)
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return 0, err
	}
	defer func() { _ = conn.Close() }()
	stop := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-stop:
		}
	}()
	defer close(stop)
	n, err := Download(conn, sid, remotePath, localPath)
	if ctx.Err() != nil {
		return n, ctx.Err()
	}
	return n, err
}

func (m *Manager) dialTransfer(ctx context.Context, sid protocol.SessionID) (*client.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	conn, err := m.dial(protocol.AttachObserver)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	err = AttachTransfer(conn, sid)
	if !stop() {
		// The watcher closed the connection on cancellation.
		_ = conn.Close()
		return nil, ctx.Err()
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}
