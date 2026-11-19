//go:build darwin

package platform

/*
#cgo LDFLAGS: -framework Carbon -framework AppKit -framework Foundation
#include <stdlib.h>

char *term_copy_input_source_id(void);
char *term_copy_input_source_name(void);
void term_install_input_source_observer(void);
*/
import "C"

import (
	"sync"
	"unsafe"
)

func copyInputString(p *C.char) string {
	if p == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(p))
	return C.GoString(p)
}

// CurrentInputSource returns the active keyboard input source's id (for
// example "com.apple.keylayout.US") and its localized name. ok is false where
// no input source is available.
func CurrentInputSource() (id, name string, ok bool) {
	id = copyInputString(C.term_copy_input_source_id())
	name = copyInputString(C.term_copy_input_source_name())
	return id, name, id != ""
}

var (
	inputSourceMu sync.Mutex
	inputSourceFn func()
)

// SetInputSourceChangeHandler registers a callback invoked when the user
// switches keyboard layout. It is safe to call from any goroutine once; the
// callback runs on its own goroutine.
func SetInputSourceChangeHandler(fn func()) {
	inputSourceMu.Lock()
	inputSourceFn = fn
	inputSourceMu.Unlock()
	C.term_install_input_source_observer()
}

//export termGoInputSourceChanged
func termGoInputSourceChanged() {
	inputSourceMu.Lock()
	fn := inputSourceFn
	inputSourceMu.Unlock()
	if fn != nil {
		go fn()
	}
}
