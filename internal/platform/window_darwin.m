//go:build darwin

#import <AppKit/AppKit.h>

static NSWindow *term_active_window(void) {
	NSWindow *win = [NSApp keyWindow];
	if (win == nil) {
		win = [NSApp mainWindow];
	}
	return win;
}

int term_window_frame(int *x, int *y, int *w, int *h) {
	NSWindow *win = term_active_window();
	if (win == nil) {
		return 0;
	}
	if (([win styleMask] & NSWindowStyleMaskFullScreen) != 0) {
		return 0;
	}
	NSRect frame = [win frame];
	*x = (int)frame.origin.x;
	*y = (int)frame.origin.y;
	*w = (int)frame.size.width;
	*h = (int)frame.size.height;
	return 1;
}

int term_set_window_frame(int x, int y, int w, int h) {
	NSWindow *win = term_active_window();
	if (win == nil) {
		return 0;
	}
	NSScreen *screen = [win screen];
	if (screen == nil) {
		screen = [NSScreen mainScreen];
	}
	if (screen == nil) {
		return 0;
	}
	NSRect visible = [screen visibleFrame];
	CGFloat width = w;
	CGFloat height = h;
	CGFloat minWidth = 320;
	CGFloat minHeight = 200;
	if (width < minWidth) {
		width = minWidth;
	}
	if (height < minHeight) {
		height = minHeight;
	}
	if (width > visible.size.width) {
		width = visible.size.width;
	}
	if (height > visible.size.height) {
		height = visible.size.height;
	}
	CGFloat px = x;
	CGFloat py = y;
	if (px < visible.origin.x) {
		px = visible.origin.x;
	}
	if (py < visible.origin.y) {
		py = visible.origin.y;
	}
	if (px + width > visible.origin.x + visible.size.width) {
		px = visible.origin.x + visible.size.width - width;
	}
	if (py + height > visible.origin.y + visible.size.height) {
		py = visible.origin.y + visible.size.height - height;
	}
	[win setFrame:NSMakeRect(px, py, width, height) display:YES];
	return 1;
}
