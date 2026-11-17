package server

import (
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"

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
	parent := os.NewFile(uintptr(fds[0]), "worker-parent")
	child := os.NewFile(uintptr(fds[1]), "worker-child")
	if parent == nil || child == nil {
		_ = unix.Close(fds[0])
		_ = unix.Close(fds[1])
		return nil, fmt.Errorf("server: worker socketpair files")
	}
	cmd := exec.Command(exe, "__worker")
	cmd.ExtraFiles = []*os.File{child}
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		_ = parent.Close()
		_ = child.Close()
		return nil, fmt.Errorf("server: start worker: %w", err)
	}
	_ = child.Close()

	w := &processWorker{
		file: parent,
		r:    protocol.NewReader(parent, protocol.DefaultLimits()),
		w:    protocol.NewWriter(parent, protocol.DefaultLimits()),
		cmd:  cmd,
		done: make(chan struct{}),
		stop: make(chan struct{}),
	}
	go func() {
		_ = cmd.Wait()
		close(w.done)
		_ = parent.Close()
	}()
	return w, nil
}

type processWorker struct {
	file *os.File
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
		if w.file != nil {
			_ = w.file.Close()
		}
		if w.cmd != nil && w.cmd.Process != nil {
			_ = w.cmd.Process.Kill()
		}
	})
	return nil
}
