package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"runtime"

	"github.com/kiltum/term/internal/platform"
)

// runInputSource implements `term input-source`: it prints the active macOS
// keyboard layout id and name, which are the keys of [cursor.layout-colors].
func runInputSource(args []string) error {
	// TIS requires the process main thread; the main goroutine starts there.
	runtime.LockOSThread()
	fs := flag.NewFlagSet("input-source", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	watch := fs.Bool("watch", false, "keep printing as the layout changes (Ctrl+C to stop)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	printCurrent := func() bool {
		id, name, ok := platform.CurrentInputSource()
		if !ok {
			return false
		}
		fmt.Printf("id:   %s\nname: %s\n", id, name)
		return true
	}
	if !printCurrent() {
		return errors.New("input sources are not available on this platform")
	}
	if !*watch {
		return nil
	}
	platform.SetInputSourceChangeHandler(func(id, name string) {
		if id == "" {
			return
		}
		// The handler runs off the main thread, so print the delivered name
		// instead of querying TIS again.
		fmt.Printf("\nid:   %s\nname: %s\n", id, name)
	})
	fmt.Println("waiting for layout changes (Ctrl+C to stop)")
	platform.RunInputSourceLoop()
	return nil
}
