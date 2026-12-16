//go:build darwin

package platform

/*
#include <stdint.h>
void term_dispatch_main(uintptr_t h);
*/
import "C"

import "runtime/cgo"

// RunOnMain schedules fn to run on the AppKit main thread and returns
// immediately. It is safe from any goroutine. Unlike Gio's Window.Run, the
// callback is queued on the AppKit main queue rather than Gio's event-loop
// channel, so it cannot be consumed re-entrantly inside FlushEvents while a
// window is being delivered events.
func RunOnMain(fn func()) {
	if fn == nil {
		return
	}
	C.term_dispatch_main(C.uintptr_t(cgo.NewHandle(fn)))
}

//export termGoRunOnMain
func termGoRunOnMain(h C.uintptr_t) {
	handle := cgo.Handle(h)
	fn := handle.Value().(func())
	handle.Delete()
	fn()
}
