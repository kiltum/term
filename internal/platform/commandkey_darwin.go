//go:build darwin

package platform

/*
int term_install_command_key_monitor(void);
*/
import "C"

import "sync/atomic"

var commandKeyHandler atomic.Pointer[func(CommandKey)]

// InstallCommandKeyHandler installs the process-wide Command+Option printable
// key monitor. It must be called on the AppKit main thread (for example through
// gio.Window.Run) and is idempotent; later calls replace the callback.
func InstallCommandKeyHandler(fn func(CommandKey)) {
	if fn == nil {
		return
	}
	commandKeyHandler.Store(&fn)
	C.term_install_command_key_monitor()
}

//export termGoCommandKey
func termGoCommandKey(ch C.int, mods C.int) {
	p := commandKeyHandler.Load()
	if p == nil {
		return
	}
	k := CommandKey{
		Name:  string(rune(ch)),
		Alt:   mods&1 != 0,
		Shift: mods&2 != 0,
		Ctrl:  mods&4 != 0,
		Super: mods&8 != 0,
	}
	(*p)(k)
}
