// Package themes exposes the embedded Ghostty theme collection.
//
// Each file is a kitty/Ghostty-style color theme named after the theme. The
// terminal reads it through internal/themes; this package only carries the
// data so it can be compiled into the binary.
package themes

import "embed"

// Files holds the embedded theme files, keyed by their file name.
//
//go:embed *
var Files embed.FS

// DisplayNames restores the original theme name for files whose name cannot
// be embedded. Go rejects apostrophes in embedded file names, so the file is
// stored without one while the catalogue keeps the upstream spelling.
//
//nolint:misspell // the map preserves upstream theme names
var DisplayNames = map[string]string{
	"Jack O Lantern":   "Jack O' Lantern",
	"Madmans Diary":    "Madman's Diary",
	"Ozzs Blizzard":    "Ozz's Blizzard",
	"Pharaohs Voltage": "Pharaoh's Voltage",
	"Puppets Master":   "Puppet's Master",
	"Unalive Em All":   "Unalive 'Em All",
	"Witches Brew":     "Witches' Brew",
	"Yngwies Strat":    "Yngwie's Strat",
}
