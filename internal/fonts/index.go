package fonts

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
)

// indexedFace is one face's metadata from the installed-font scan. Only names
// are kept; the data is read when a family actually matches. The OS font tree
// is stable for the life of a process, and an index turns the several lookups
// a window needs (primary, three styles, fallbacks) into one directory walk.
type indexedFace struct {
	path      string
	index     int
	family    string
	full      string
	post      string
	subfamily string
	style     Style
}

var defaultFontIndex struct {
	once  sync.Once
	faces []indexedFace
}

func defaultFaces() []indexedFace {
	defaultFontIndex.once.Do(func() {
		defaultFontIndex.faces = buildFontIndex(DefaultDirs())
	})
	return defaultFontIndex.faces
}

func buildFontIndex(dirs []string) []indexedFace {
	var out []indexedFace
	seen := make(map[string]bool)
	for _, dir := range dirs {
		walkFontFiles(dir, func(path string) {
			abs, err := filepath.Abs(path)
			if err != nil || seen[abs] {
				return
			}
			seen[abs] = true
			data, err := readFile(path)
			if err != nil {
				return
			}
			coll, err := opentype.ParseCollection(data)
			if err != nil {
				return
			}
			var buf sfnt.Buffer
			for i := 0; i < coll.NumFonts(); i++ {
				f, err := coll.Font(i)
				if err != nil {
					continue
				}
				family, _ := f.Name(&buf, sfnt.NameIDFamily)
				full, _ := f.Name(&buf, sfnt.NameIDFull)
				post, _ := f.Name(&buf, sfnt.NameIDPostScript)
				sub, _ := f.Name(&buf, sfnt.NameIDSubfamily)
				out = append(out, indexedFace{
					path: path, index: i,
					family: strings.TrimSpace(family), full: strings.TrimSpace(full),
					post: strings.TrimSpace(post), subfamily: sub,
					style: subfamilyStyle(sub),
				})
			}
		})
	}
	return out
}

func (e indexedFace) matches(family string) bool {
	for _, name := range [...]string{e.family, e.full, e.post} {
		if strings.EqualFold(name, family) {
			return true
		}
	}
	return false
}

func (e indexedFace) load() (Face, error) {
	data, err := readFile(e.path)
	if err != nil {
		return Face{}, err
	}
	return Face{Data: data, Index: e.index, Path: e.path}, nil
}

// resolveDefaultFamily answers a family lookup from the default index,
// preserving ResolveDirs's regular-face preference and search order.
func resolveDefaultFamily(family string) (Face, error) {
	return resolveIndexedFamily(defaultFaces(), family)
}

func resolveIndexedFamily(faces []indexedFace, family string) (Face, error) {
	var first *indexedFace
	for i := range faces {
		if !faces[i].matches(family) {
			continue
		}
		if faces[i].style == StyleRegular {
			return faces[i].load()
		}
		if first == nil {
			first = &faces[i]
		}
	}
	if first != nil {
		return first.load()
	}
	return Face{}, fmt.Errorf("fonts: family %q not found in %s", family, strings.Join(DefaultDirs(), ", "))
}

func resolveDefaultStyle(family string, want Style) (Face, bool, error) {
	return resolveIndexedStyle(defaultFaces(), family, want)
}

func resolveIndexedStyle(faces []indexedFace, family string, want Style) (Face, bool, error) {
	haveFamily := false
	for _, f := range faces {
		if !f.matches(family) {
			continue
		}
		haveFamily = true
		if f.style == want {
			face, err := f.load()
			return face, err == nil, err
		}
	}
	if haveFamily {
		return Face{}, false, nil
	}
	return Face{}, false, fmt.Errorf("fonts: family %q not found in %s", family, strings.Join(DefaultDirs(), ", "))
}

// sameDirs reports whether dirs is the platform's default font search list.
func sameDirs(dirs []string) bool {
	def := DefaultDirs()
	if len(dirs) != len(def) {
		return false
	}
	for i := range dirs {
		if strings.TrimSpace(dirs[i]) != strings.TrimSpace(def[i]) {
			return false
		}
	}
	return true
}
