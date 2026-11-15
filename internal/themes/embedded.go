package themes

import (
	"fmt"
	"io/fs"
	"sort"
	"strings"

	themefiles "github.com/kiltum/term/themes"
)

// embeddedEntry identifies one theme file in the embedded collection.
type embeddedEntry struct {
	// name is the canonical theme name, which is the file name.
	name string
	// path is the name inside the embedded filesystem.
	path string
}

var (
	// embeddedIndex maps the case-insensitive theme name to its file.
	embeddedIndex = map[string]embeddedEntry{}
	// embeddedNames is the sorted canonical names in the collection.
	embeddedNames []string
)

func init() {
	entries, err := fs.ReadDir(themefiles.Files, ".")
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		// embed.go and PROVENANCE.md live beside the themes.
		if strings.HasSuffix(name, ".go") || strings.HasSuffix(name, ".md") {
			continue
		}
		canonical := name
		if display, ok := themefiles.DisplayNames[name]; ok {
			canonical = display
		}
		key := strings.ToLower(strings.TrimSpace(canonical))
		if _, ok := builtins[key]; ok {
			continue
		}
		if _, ok := embeddedIndex[key]; ok {
			continue
		}
		entry := embeddedEntry{name: canonical, path: name}
		embeddedIndex[key] = entry
		// The safe file name is also accepted, so "Witches Brew" finds the
		// theme shown as "Witches' Brew".
		if fileKey := strings.ToLower(strings.TrimSpace(name)); fileKey != key {
			if _, ok := embeddedIndex[fileKey]; !ok {
				embeddedIndex[fileKey] = entry
			}
		}
	}
	seen := map[string]bool{}
	for _, entry := range embeddedIndex {
		if seen[entry.name] {
			continue
		}
		seen[entry.name] = true
		embeddedNames = append(embeddedNames, entry.name)
	}
	sort.Strings(embeddedNames)
}

// LoadBuiltin returns an embedded or hand-written built-in theme by name.
// Names are case-insensitive and surrounding whitespace is ignored. The
// returned Theme.Name is the canonical spelling from the catalogue.
func LoadBuiltin(name string) (Theme, error) {
	key := strings.ToLower(strings.TrimSpace(name))
	if theme, ok := builtins[key]; ok {
		return theme, nil
	}
	entry, ok := embeddedIndex[key]
	if !ok {
		return Theme{}, fmt.Errorf("themes: unknown theme %q", name)
	}
	data, err := themefiles.Files.ReadFile(entry.path)
	if err != nil {
		return Theme{}, fmt.Errorf("themes: read embedded theme %q: %w", entry.name, err)
	}
	theme, err := parseContent(entry.path, data)
	if err != nil {
		return Theme{}, fmt.Errorf("themes: embedded theme %q: %w", entry.name, err)
	}
	theme.Name = entry.name
	return theme, nil
}
