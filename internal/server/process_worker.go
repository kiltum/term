package server

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/kiltum/term/internal/protocol"
)

// NewProcessWorker is the production worker factory. It spawns a child process
// running the launcher's hidden __worker mode with an inherited socketpair.
func NewProcessWorker(protocol.PaneID, protocol.GridSize, protocol.CellSize, protocol.WorkerSessionConfig) (Worker, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("server: worker executable: %w", err)
	}
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		return nil, fmt.Errorf("server: worker socketpair: %w", err)
	}
	// ExtraFiles duplicates the child descriptor onto fd 3; the originals must
	// not leak into the worker or into shells spawned by it.
	unix.CloseOnExec(fds[0])
	unix.CloseOnExec(fds[1])
	parentFile := os.NewFile(uintptr(fds[0]), "worker-parent")
	child := os.NewFile(uintptr(fds[1]), "worker-child")
	if parentFile == nil || child == nil {
		_ = unix.Close(fds[0])
		_ = unix.Close(fds[1])
		return nil, fmt.Errorf("server: worker socketpair files")
	}
	// A net.Conn wraps the socketpair with the runtime poller, so the core can
	// set read deadlines during a handoff pause.
	parentConn, err := net.FileConn(parentFile)
	_ = parentFile.Close()
	if err != nil {
		_ = child.Close()
		return nil, fmt.Errorf("server: worker connection: %w", err)
	}
	cmd := exec.Command(exe, "__worker")
	cmd.ExtraFiles = []*os.File{child}
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		_ = parentConn.Close()
		_ = child.Close()
		return nil, fmt.Errorf("server: start worker: %w", err)
	}
	_ = child.Close()

	w := &processWorker{
		conn: parentConn,
		r:    protocol.NewReader(parentConn, protocol.DefaultLimits()),
		w:    protocol.NewWriter(parentConn, protocol.DefaultLimits()),
		cmd:  cmd,
		done: make(chan struct{}),
		stop: make(chan struct{}),
	}
	go func() {
		_ = cmd.Wait()
		close(w.done)
		_ = parentConn.Close()
	}()
	return w, nil
}

type processWorker struct {
	conn net.Conn
	r    *protocol.Reader
	w    *protocol.Writer
	cmd  *exec.Cmd
	done chan struct{}
	stop chan struct{}
	once sync.Once
}

func (w *processWorker) Send(m protocol.Message) error {
	return w.w.WriteMessage(m)
}

func (w *processWorker) Recv() (protocol.Message, error) {
	return w.r.ReadMessage()
}

func (w *processWorker) Done() <-chan struct{} { return w.done }

func (w *processWorker) Close() error {
	w.once.Do(func() {
		close(w.stop)
		if w.conn != nil {
			_ = w.conn.Close()
		}
		if w.cmd != nil && w.cmd.Process != nil {
			_ = w.cmd.Process.Kill()
		}
	})
	return nil
}

// handoffFD exposes the core side of the worker channel for SCM_RIGHTS during
// a graceful handoff.
func (w *processWorker) handoffFD() (int, error) {
	sc, ok := w.conn.(syscall.Conn)
	if !ok {
		return 0, errors.New("server: worker connection has no descriptor")
	}
	raw, err := sc.SyscallConn()
	if err != nil {
		return 0, err
	}
	fd := -1
	if err := raw.Control(func(f uintptr) { fd = int(f) }); err != nil {
		return 0, err
	}
	if fd < 0 {
		return 0, errors.New("server: worker connection has no descriptor")
	}
	return fd, nil
}

// pauseReads wakes a blocked Recv so the old core stops competing with the new
// core for frames on the handed-over descriptor.
func (w *processWorker) pauseReads() error { return w.conn.SetReadDeadline(time.Now()) }

// resumeReads clears the pause deadline after an aborted handoff.
func (w *processWorker) resumeReads() error { return w.conn.SetReadDeadline(time.Time{}) }
