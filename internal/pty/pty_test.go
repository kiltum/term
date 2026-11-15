//go:build darwin || linux

package pty

import (
	"testing"

	"golang.org/x/sys/unix"
)

func TestResizePixelsSetsWinsize(t *testing.T) {
	process, err := Start(Config{
		Name: "/bin/cat",
		Cols: 80,
		Rows: 24,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if process.Cmd.Process != nil {
			_ = process.Cmd.Process.Kill()
		}
		_ = process.PTY.Close()
		_ = process.Cmd.Wait()
	}()

	if err := process.ResizePixels(100, 30, 1700, 1020); err != nil {
		t.Fatal(err)
	}
	ws, err := unix.IoctlGetWinsize(int(process.PTY.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		t.Fatal(err)
	}
	if ws.Col != 100 || ws.Row != 30 || ws.Xpixel != 1700 || ws.Ypixel != 1020 {
		t.Fatalf("winsize = %+v", *ws)
	}
}
