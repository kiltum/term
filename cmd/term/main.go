// Command term is the terminal emulator entry point.
//
// The implementation is built bottom-up: the VT core lands first (see
// docs/ROADMAP.md), then the Gio window, then the full protocol surface.
package main

import (
	"flag"
	"fmt"
	"os"
)

// version is overridden at build time:
//
//	go build -ldflags "-X main.version=$(git describe --tags --always --dirty)"
var version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("term %s\n", version)
		return
	}

	fmt.Fprintln(os.Stderr, "term: terminal UI is not implemented yet; see docs/ROADMAP.md")
	os.Exit(1)
}
