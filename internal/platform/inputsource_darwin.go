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
	inputSourceMu     sync.Mutex
	inputSourceFn     func(id, name string)
	inputSourceCh     = make(chan inputSource, 1)
	inputSourceLaunch sync.Once
)

type inputSource struct {
	id, name string
}

// SetInputSourceChangeHandler registers fn for the active input source. It is
// called with the result of every QueryInputSource and whenever the user
// switches keyboard layout, and receives an empty id when no source is
// available. fn runs on one dispatcher goroutine, never on the AppKit main
// thread: calling back into the UI there deadlocks Gio (Window.Invalidate takes
// invMu and then FlushEvents/nextEvent re-locks it on the main thread).
func SetInputSourceChangeHandler(fn func(id, name string)) {
	setInputSourceHandler(fn)
	C.term_install_input_source_observer()
}

func setInputSourceHandler(fn func(id, name string)) {
	inputSourceMu.Lock()
	inputSourceFn = fn
	inputSourceMu.Unlock()
	inputSourceLaunch.Do(func() {
		go func() {
			for src := range inputSourceCh {
				inputSourceMu.Lock()
				fn := inputSourceFn
				inputSourceMu.Unlock()
				if fn != nil {
					fn(src.id, src.name)
				}
			}
		}()
	})
}

// deliverInputSource queues the newest source without ever blocking the AppKit
// main thread. Only the latest pending value matters; the dispatcher applies
// it in order.
func deliverInputSource(id, name string) {
	src := inputSource{id: id, name: name}
	select {
	case inputSourceCh <- src:
	default:
		select {
		case <-inputSourceCh:
		default:
		}
		select {
		case inputSourceCh <- src:
		default:
		}
	}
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
func termGoInputSourceDelivered(idp, namep *C.char) {
	deliverInputSource(copyInputString(idp), copyInputString(namep))
}
