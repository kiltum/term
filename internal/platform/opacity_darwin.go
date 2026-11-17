//go:build darwin

package platform

/*
int term_set_window_opacity(double alpha);
*/
import "C"

import "errors"

// SetWindowOpacity sets the opacity of every Gio terminal window. It must be
// called on the AppKit main thread (for example through gio.Window.Run).
// alpha is clamped by the caller to the configured 0.1..1 range.
func SetWindowOpacity(alpha float64) error {
	if alpha < 0.1 {
		alpha = 0.1
	}
	if alpha > 1 {
		alpha = 1
	}
	if C.term_set_window_opacity(C.double(alpha)) == 0 {
		return errors.New("platform: no terminal window for opacity")
	}
	return nil
}
