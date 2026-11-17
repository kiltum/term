//go:build darwin

#import <AppKit/AppKit.h>

extern int termGoKeyChord(int ch, int mods, int down);

// termUSKeyChar maps a US/ANSI key code to its base character. It is the
// fallback when the active keyboard layout produces a non-ASCII character:
// Command+Option shortcuts should not depend on the input source.
static unichar termUSKeyChar(unsigned short code) {
	switch (code) {
	case 0x00: return 'a';
	case 0x01: return 's';
	case 0x02: return 'd';
	case 0x03: return 'f';
	case 0x04: return 'h';
	case 0x05: return 'g';
	case 0x06: return 'z';
	case 0x07: return 'x';
	case 0x08: return 'c';
	case 0x09: return 'v';
	case 0x0b: return 'b';
	case 0x0c: return 'q';
	case 0x0d: return 'w';
	case 0x0e: return 'e';
	case 0x0f: return 'r';
	case 0x10: return 'y';
	case 0x11: return 't';
	case 0x12: return '1';
	case 0x13: return '2';
	case 0x14: return '3';
	case 0x15: return '4';
	case 0x16: return '6';
	case 0x17: return '5';
	case 0x18: return '=';
	case 0x19: return '9';
	case 0x1a: return '7';
	case 0x1b: return '-';
	case 0x1c: return '8';
	case 0x1d: return '0';
	case 0x1e: return ']';
	case 0x1f: return 'o';
	case 0x20: return 'u';
	case 0x21: return '[';
	case 0x22: return 'i';
	case 0x23: return 'p';
	case 0x25: return 'l';
	case 0x26: return 'j';
	case 0x27: return '\'';
	case 0x28: return 'k';
	case 0x29: return ';';
	case 0x2a: return '\\';
	case 0x2b: return ',';
	case 0x2c: return '/';
	case 0x2d: return 'n';
	case 0x2e: return 'm';
	case 0x2f: return '.';
	case 0x32: return '`';
	default: return 0;
	}
}

static id termKeyChordMonitor = nil;

// term_install_key_chord_monitor intercepts printable Control chords (and
// Command+Option chords) before AppKit/Gio name or drop them. It must run on
// the main thread. Only Gio terminal views are intercepted, so text fields in
// native dialogs keep their normal editing keys.
int term_install_key_chord_monitor(void) {
	if (termKeyChordMonitor != nil) {
		return 1;
	}
	NSEventMask mask = NSEventMaskKeyDown | NSEventMaskKeyUp;
	termKeyChordMonitor = [NSEvent addLocalMonitorForEventsMatchingMask:mask
		handler:^NSEvent *(NSEvent *event) {
			NSWindow *window = [event window];
			Class gioView = NSClassFromString(@"GioView");
			if (window == nil || gioView == nil || ![[window contentView] isKindOfClass:gioView]) {
				return event;
			}
			NSEventModifierFlags flags = [event modifierFlags];
			BOOL control = (flags & NSEventModifierFlagControl) != 0;
			BOOL command = (flags & NSEventModifierFlagCommand) != 0;
			BOOL option = (flags & NSEventModifierFlagOption) != 0;
			BOOL commandOption = command && option;
			BOOL commandOnly = command && !option && !control;
			if (!control && !commandOption && !commandOnly) {
				return event;
			}
			unichar ch = 0;
			NSString *base = [event charactersIgnoringModifiers];
			if ([base length] == 1) {
				unichar c = [base characterAtIndex:0];
				if (c >= 0x21 && c <= 0x7e) {
					ch = c;
				}
			}
			if (ch == 0) {
				ch = termUSKeyChar([event keyCode]);
			}
			// Space, Return, Tab, Escape, arrows and function keys keep the
			// normal Gio path; only printable base keys are remapped here.
			if (ch == 0) {
				return event;
			}
			int mods = 0;
			if (flags & NSEventModifierFlagOption) mods |= 1;
			if (flags & NSEventModifierFlagShift) mods |= 2;
			if (flags & NSEventModifierFlagControl) mods |= 4;
			if (flags & NSEventModifierFlagCommand) mods |= 8;
			int down = [event type] == NSEventTypeKeyDown ? 1 : 0;
			int handled = termGoKeyChord((int)ch, mods, down);
			// Control chords always belong to the terminal. A Command chord is
			// consumed only when [keybindings] owns it; otherwise AppKit keeps
			// its menu equivalents (Hide, Minimize, Spotlight, ...).
			return handled ? nil : event;
		}];
	return termKeyChordMonitor != nil;
}
