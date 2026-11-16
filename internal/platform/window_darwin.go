//go:build darwin

package platform

/*
int term_window_frame(int *x, int *y, int *w, int *h);
int term_set_window_frame(int x, int y, int w, int h);
*/
import "C"

import "errors"

// WindowFrame returns the active window's frame in screen points. It must be
// called on the AppKit main thread, such as through app.Window.Run.
func WindowFrame() (Frame, error) {
	var x, y, w, h C.int
	if C.term_window_frame(&x, &y, &w, &h) == 0 {
		return Frame{}, errors.New("platform: active window frame unavailable")
	}
	return Frame{X: int(x), Y: int(y), Width: int(w), Height: int(h)}, nil
}

// SetWindowFrame applies a saved frame, clamped to the visible screen so a
// monitor that disappeared cannot leave the window off-screen. It must be
// called on the AppKit main thread.
func SetWindowFrame(f Frame) error {
	if !f.Valid() {
		return errors.New("platform: invalid window frame")
	}
	if C.term_set_window_frame(C.int(f.X), C.int(f.Y), C.int(f.Width), C.int(f.Height)) == 0 {
		return errors.New("platform: active window unavailable")
	}
	return nil
}
