//go:build darwin

package platform

/*
void term_disable_press_and_hold(void);
*/
import "C"

// DisablePressAndHold turns off macOS's press-and-hold accent picker for this
// application. Without it, holding a character key opens the accented-variants
// popup instead of repeating the key into the terminal. The preference is the
// app's own domain; call it before the application and its input context start.
func DisablePressAndHold() {
	C.term_disable_press_and_hold()
}
