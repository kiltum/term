//go:build darwin

// Tracks the active macOS keyboard layout so the UI can react to switches,
// for example with a per-layout cursor color. Input methods are not separate
// sources here: TIS reports the layout they use.

#import <Carbon/Carbon.h>
#import <AppKit/AppKit.h>

// Implemented in Go; see inputsource_darwin.go.
extern void termGoInputSourceChanged(void);
extern void termGoInputSourceDelivered(char *id, char *name);

static char *term_copy_cfstring(CFStringRef s) {
	if (s == NULL) {
		return NULL;
	}
	CFIndex len = CFStringGetMaximumSizeForEncoding(CFStringGetLength(s), kCFStringEncodingUTF8) + 1;
	char *buf = malloc((size_t)len);
	if (buf == NULL) {
		return NULL;
	}
	if (!CFStringGetCString(s, buf, len, kCFStringEncodingUTF8)) {
		free(buf);
		return NULL;
	}
	return buf;
}

// term_copy_input_source_id returns a malloc'd UTF-8 input-source id, or NULL.
// TIS asserts when queried off the main thread in an application process, so
// other threads get NULL instead of a crash.
char *term_copy_input_source_id(void) {
	if (![NSThread isMainThread]) {
		return NULL;
	}
	TISInputSourceRef src = TISCopyCurrentKeyboardLayoutInputSource();
	if (src == NULL) {
		return NULL;
	}
	char *out = term_copy_cfstring((CFStringRef)TISGetInputSourceProperty(src, kTISPropertyInputSourceID));
	CFRelease(src);
	return out;
}

// term_copy_input_source_name returns a malloc'd localized name, or NULL.
char *term_copy_input_source_name(void) {
	if (![NSThread isMainThread]) {
		return NULL;
	}
	TISInputSourceRef src = TISCopyCurrentKeyboardLayoutInputSource();
	if (src == NULL) {
		return NULL;
	}
	char *out = term_copy_cfstring((CFStringRef)TISGetInputSourceProperty(src, kTISPropertyLocalizedName));
	CFRelease(src);
	return out;
}

// term_run_input_source_loop runs the main run loop so main-queue TIS queries
// can execute. It blocks until the loop is stopped; Ctrl+C ends the process.
// Call it on the main thread only.
void term_run_input_source_loop(void) {
	CFRunLoopRun();
}

// term_query_input_source reads the active input source on the main queue and
// hands the id (or NULL) back to Go. It never blocks the caller: Gio's
// Window.Run cannot be used here because it queues through the frame loop,
// which may be idle (no receiver, no wakeup).
void term_query_input_source(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		termGoInputSourceDelivered(term_copy_input_source_id(), term_copy_input_source_name());
	});
}

// term_install_input_source_observer subscribes to layout switches once. The
// notification arrives on a background thread, so it only schedules a query.
void term_install_input_source_observer(void) {
	static BOOL installed = NO;
	if (installed) {
		return;
	}
	installed = YES;
	NSDistributedNotificationCenter *center = [NSDistributedNotificationCenter defaultCenter];
	[center addObserverForName:(__bridge NSString *)kTISNotifySelectedKeyboardInputSourceChanged
	                    object:nil
	                     queue:nil
	                usingBlock:^(NSNotification *note) {
		                term_query_input_source();
	                }];
}
