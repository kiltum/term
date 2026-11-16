// Package icon embeds the application artwork so the running binary can set
// its Dock icon without depending on the working directory or a bundle.
package icon

import _ "embed"

// PNG is the 512x512 terminal icon on the macOS icon grid: the artwork plate
// is 412x412 centered on a transparent canvas, so the Dock renders it at the
// same size as other applications. macOS scales it for the Dock and the
// application switcher; the .icns, .ico and hicolor files under platform/ are
// for packaged builds.
//
//go:embed png/terminal-512.png
var PNG []byte
