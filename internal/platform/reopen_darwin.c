//go:build darwin

#include <objc/objc.h>
#include <objc/runtime.h>

// Implemented in Go; see darwin_selectors.go.
extern void termGoReopen(void);

// A Dock click with no visible windows asks the application to reopen. The
// Gio app delegate does not implement this, so add it: the Go callback opens a
// window again. Windows that are already visible are left alone.
static BOOL term_applicationShouldHandleReopen(id self, SEL _cmd, id app, BOOL hasVisibleWindows) {
	if (!hasVisibleWindows) {
		termGoReopen();
	}
	return YES;
}

void term_install_reopen_handler(void) {
	static int installed = 0;
	if (installed) {
		return;
	}
	Class cls = objc_getClass("GioAppDelegate");
	if (cls == nil) {
		return;
	}
	installed = 1;
	class_replaceMethod(cls,
		sel_registerName("applicationShouldHandleReopen:hasVisibleWindows:"),
		(IMP)term_applicationShouldHandleReopen,
		"c@:@c");
}
