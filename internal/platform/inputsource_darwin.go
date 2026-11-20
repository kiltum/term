//go:build darwin

package platform

/*
#cgo LDFLAGS: -framework Carbon -framework AppKit -framework Foundation
#include <stdlib.h>

char *term_copy_input_source_id(void);
char *term_copy_input_source_name(void);
void term_query_input_source(void);
void term_install_input_source_observer(void);
void term_run_input_source_loop(void);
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
// no input source is available or when called off the main thread. Use
// QueryInputSource from an application.
func CurrentInputSource() (id, name string, ok bool) {
	id = copyInputString(C.term_copy_input_source_id())
	name = copyInputString(C.term_copy_input_source_name())
	return id, name, id != ""
}

var (
	inputSourceMu sync.Mutex
	inputSourceFn func(id string)
)

// SetInputSourceChangeHandler registers fn for the active input source. It is
// called once with the result of every QueryInputSource and whenever the user
// switches keyboard layout. fn runs on the AppKit main thread and receives an
// empty id when no source is available.
func SetInputSourceChangeHandler(fn func(id string)) {
	inputSourceMu.Lock()
	inputSourceFn = fn
	inputSourceMu.Unlock()
	C.term_install_input_source_observer()
}

// QueryInputSource asks for the active input source. The read happens on the
// AppKit main thread; the handler set with SetInputSourceChangeHandler
// receives the id. It never blocks and is safe from any goroutine.
func QueryInputSource() {
	C.term_query_input_source()
}

// RunInputSourceLoop runs the main run loop so main-queue queries are
// delivered. It blocks and is only for command-line tools: the GUI already
// runs a loop. Call it on the main thread.
func RunInputSourceLoop() {
	C.term_run_input_source_loop()
}

//export termGoInputSourceDelivered
func termGoInputSourceDelivered(p *C.char) {
	id := copyInputString(p)
	inputSourceMu.Lock()
	fn := inputSourceFn
	inputSourceMu.Unlock()
	if fn != nil {
		fn(id)
	}
}
