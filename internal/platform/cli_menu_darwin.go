//go:build darwin

package platform

/*
#cgo LDFLAGS: -framework AppKit -framework Foundation

void term_install_cli_menu(void);
*/
import "C"

import "sync"

var (
	installCLIMu sync.Mutex
	installCLIFn func()
)

// SetInstallCLIHandler registers what the app-menu item "Install Command Line
// Tool…" runs. Call it before the first window opens.
func SetInstallCLIHandler(fn func()) {
	installCLIMu.Lock()
	installCLIFn = fn
	installCLIMu.Unlock()
}

// InstallCLIMenu inserts the menu item. It must run on the AppKit main thread
// (schedule it through app.Window.Run), after the main menu exists. Repeated
// calls are no-ops.
func InstallCLIMenu() {
	C.term_install_cli_menu()
}

//export termGoInstallCLI
func termGoInstallCLI() {
	installCLIMu.Lock()
	fn := installCLIFn
	installCLIMu.Unlock()
	if fn != nil {
		// File work and the result dialog must not block AppKit's main thread.
		go fn()
	}
}
