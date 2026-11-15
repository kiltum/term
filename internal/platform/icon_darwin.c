//go:build darwin

#include <objc/objc.h>
#include <objc/runtime.h>
#include <objc/message.h>

// term_set_app_icon installs a PNG as NSApplication.applicationIconImage. It
// is called on the main thread through Gio's Window.Run. Returns 1 on success.
int term_set_app_icon(const void *bytes, int len) {
	Class dataCls = objc_getClass("NSData");
	Class imageCls = objc_getClass("NSImage");
	Class appCls = objc_getClass("NSApplication");
	if (dataCls == nil || imageCls == nil || appCls == nil) {
		return 0;
	}
	// dataWithBytes:length: copies the bytes, so the Go slice may be reused
	// immediately after this returns.
	id data = ((id (*)(id, SEL, const void *, unsigned long))objc_msgSend)(
		(id)dataCls,
		sel_registerName("dataWithBytes:length:"),
		bytes,
		(unsigned long)len);
	if (data == nil) {
		return 0;
	}
	id image = ((id (*)(id, SEL))objc_msgSend)((id)imageCls, sel_registerName("alloc"));
	image = ((id (*)(id, SEL, id))objc_msgSend)(image, sel_registerName("initWithData:"), data);
	if (image == nil) {
		return 0;
	}
	id app = ((id (*)(id, SEL))objc_msgSend)((id)appCls, sel_registerName("sharedApplication"));
	if (app == nil) {
		((void (*)(id, SEL))objc_msgSend)(image, sel_registerName("release"));
		return 0;
	}
	((void (*)(id, SEL, id))objc_msgSend)(app, sel_registerName("setApplicationIconImage:"), image);
	((void (*)(id, SEL))objc_msgSend)(image, sel_registerName("release"));
	return 1;
}
