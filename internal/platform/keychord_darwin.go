//go:build darwin

package platform

/*
int term_install_key_chord_monitor(void);
*/
import "C"

import "sync/atomic"

var keyChordHandler atomic.Pointer[func(KeyChord)]

// InstallKeyChordHandler installs the process-wide printable modified-chord
// monitor. It must be called on the AppKit main thread (for example through
// gio.Window.Run) and is idempotent; later calls replace the callback.
func InstallKeyChordHandler(fn func(KeyChord)) {
	if fn == nil {
		return
	}
	keyChordHandler.Store(&fn)
	C.term_install_key_chord_monitor()
}

//export termGoKeyChord
func termGoKeyChord(ch C.int, mods C.int, down C.int) {
	p := keyChordHandler.Load()
	if p == nil {
		return
	}
	k := KeyChord{
		Name:  string(rune(ch)),
		Alt:   mods&1 != 0,
		Shift: mods&2 != 0,
		Ctrl:  mods&4 != 0,
		Super: mods&8 != 0,
		Down:  down != 0,
	}
	(*p)(k)
}
