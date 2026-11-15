//go:build darwin

#include <objc/objc.h>
#include <objc/runtime.h>

// A terminal receives every key as terminal input. AppKit nevertheless runs
// Ctrl+O, Ctrl+I, Ctrl+D and friends through -[NSResponder
// doCommandBySelector:], and the default chain ends in the system alert sound
// when nothing handles the selector. Gio deliberately hands unhandled
// shortcuts back to AppKit, so the beep fires next to the byte the terminal
// actually sends.
//
// Adding a no-op -doCommandBySelector: to NSWindow stops that fall-through for
// this process. Gio still runs its own callback first and only reaches the
// chain member when it does not handle the selector; the terminal's audible
// bell is a separate osascript child, so it is unaffected.
static void term_noop_doCommandBySelector(id self, SEL _cmd, SEL action) {}

void term_silence_unhandled_selectors(void) {
	static int installed = 0;
	if (installed) {
		return;
	}
	installed = 1;
	Class cls = objc_getClass("NSWindow");
	if (cls == nil) {
		return;
	}
	SEL sel = sel_registerName("doCommandBySelector:");
	// class_replaceMethod adds an override to this class (and only this class),
	// even when the implementation is currently inherited from NSResponder.
	class_replaceMethod(cls, sel, (IMP)term_noop_doCommandBySelector, "v@::");
}

// term_selector_override_installed reports whether the NSWindow override is in
// place. It exists for the platform test; a mistyped class or selector would
// otherwise silently leave the beep in place.
int term_selector_override_installed(void) {
	Class cls = objc_getClass("NSWindow");
	if (cls == nil) {
		return 0;
	}
	Method m = class_getInstanceMethod(cls, sel_registerName("doCommandBySelector:"));
	return m != NULL && method_getImplementation(m) == (IMP)term_noop_doCommandBySelector;
}
