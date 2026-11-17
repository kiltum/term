//go:build darwin

#import <AppKit/AppKit.h>

// term_set_window_opacity applies alpha to every Gio terminal window. It must
// run on the AppKit main thread. Other windows (dialogs, panels) are untouched.
int term_set_window_opacity(double alpha) {
	Class gioView = NSClassFromString(@"GioView");
	if (gioView == nil) {
		return 0;
	}
	int changed = 0;
	for (NSWindow *window in [NSApp windows]) {
		if (![[window contentView] isKindOfClass:gioView]) {
			continue;
		}
		[window setAlphaValue:(CGFloat)alpha];
		changed = 1;
	}
	return changed;
}
