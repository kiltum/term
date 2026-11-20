//go:build darwin

#import <Foundation/Foundation.h>

// term_disable_press_and_hold sets the app-domain preference the macOS input
// method reads when it decides between key repeat and the accent menu. Writing
// it through CFPreferences makes it visible to the input system and persists
// it for the application, without touching the user's global defaults.
void term_disable_press_and_hold(void) {
	CFPreferencesSetAppValue(CFSTR("ApplePressAndHoldEnabled"), kCFBooleanFalse,
	                         kCFPreferencesCurrentApplication);
	CFPreferencesAppSynchronize(kCFPreferencesCurrentApplication);
}
