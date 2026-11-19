//go:build darwin

// Adds "Install Command Line Tool…" to the application menu. Gio builds the
// main menu once in gio_main (Hide, Quit); the item is inserted from the
// AppKit main thread after launch through app.Window.Run.

#import <AppKit/AppKit.h>
#include <objc/runtime.h>

// Implemented in Go; see cli_menu_darwin.go.
extern void termGoInstallCLI(void);

static void term_install_cli_action(id self, SEL _cmd, id sender) {
	termGoInstallCLI();
}

void term_install_cli_menu(void) {
	@autoreleasepool {
		static BOOL installed = NO;
		if (installed) {
			return;
		}
		Class cls = objc_getClass("GioAppDelegate");
		if (cls == nil) {
			return; // not launched yet; a later call installs it
		}
		installed = YES;
		class_addMethod(cls, sel_registerName("termInstallCLI:"), (IMP)term_install_cli_action, "v@:@");

		NSApplication *app = [NSApplication sharedApplication];
		id delegate = [app delegate];
		NSMenu *bar = [app mainMenu];
		if (delegate == nil || bar == nil || bar.numberOfItems == 0) {
			return;
		}
		NSMenuItem *appItem = [bar itemAtIndex:0];
		NSMenu *menu = [appItem submenu];
		if (menu == nil) {
			return;
		}
		NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:@"Install Command Line Tool…"
		                                              action:@selector(termInstallCLI:)
		                                       keyEquivalent:@""];
		item.target = delegate;
		[menu insertItem:item atIndex:0];
#if !__has_feature(objc_arc)
		[item release];
#endif
	}
}
