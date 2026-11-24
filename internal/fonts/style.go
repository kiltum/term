package fonts

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
)

// Style selects one face of a font family.
type Style uint8

// Font styles.
const (
	StyleRegular Style = iota
	StyleBold
	StyleItalic
	StyleBoldItalic
)

// String returns the style's config name.
func (s Style) String() string {
	switch s {
	case StyleBold:
		return "bold"
	case StyleItalic:
		return "italic"
	case StyleBoldItalic:
		return "bold-italic"
	case StyleRegular:
		return "regular"
	default:
		return "regular"
	}
}

// ResolveStyle loads a face for style. An explicit file is used as-is (the
// caller selected that face). A family is searched for a face whose subfamily
// matches the style; found is false when the family exists but has no such
// face, letting the caller fall back to the regular face. An empty family and
// file is an error, matching Resolve.
func ResolveStyle(family, file string, index int, style Style) (Face, bool, error) {
	if style == StyleRegular || file != "" {
		face, err := Resolve(family, file, index)
		return face, err == nil, err
	}
	if strings.TrimSpace(family) == "" {
		return Face{}, false, errors.New("fonts: no font family or font file specified")
	}
	return ResolveDirsStyle(family, style, DefaultDirs())
}

// ResolveDirsStyle searches dirs for a face of family with the requested
// style. It is ResolveDirs with the style made explicit. found is false (with
// no error) when the family exists but has no matching face; an unknown family
// is an error that names the searched directories.
func ResolveDirsStyle(family string, style Style, dirs []string) (Face, bool, error) {
	family = strings.TrimSpace(family)
	if family == "" {
		return Face{}, false, errors.New("fonts: empty font family")
	}
	if style == StyleRegular {
		face, err := ResolveDirs(family, dirs)
		return face, err == nil, err
	}
	if sameDirs(dirs) {
		return resolveDefaultStyle(family, style)
	}

	searched := make([]string, 0, len(dirs))
	haveFamily := false
	for _, dir := range dirs {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		searched = append(searched, dir)
		face, familyFound, styleFound := searchStyleDir(dir, family, style)
		haveFamily = haveFamily || familyFound
		if styleFound {
			return *face, true, nil
		}
	}
	if !haveFamily {
		if len(searched) == 0 {
			return Face{}, false, fmt.Errorf("fonts: family %q not found: no font directories specified", family)
		}
		return Face{}, false, fmt.Errorf("fonts: family %q not found in %s", family, strings.Join(searched, ", "))
	}
	return Face{}, false, nil
}

// searchStyleDir walks one root for a face of family with the requested style.
// It returns the first exact style match, whether any face of the family was
// seen, and whether the style was found.
func searchStyleDir(root, family string, style Style) (*Face, bool, bool) {
	var (
		match      *Face
		haveFamily bool
		haveStyle  bool
	)
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() && path != root {
				return fs.SkipDir
			}
			return nil
		}
		if path != root && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if path != root && depthBelow(root, path) >= maxSearchDepth {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !isFontFile(d.Name()) {
			return nil
		}
		face, familyFound, styleFound := matchStyleFile(path, family, style)
		haveFamily = haveFamily || familyFound
		if styleFound {
			match = face
			haveStyle = true
			return filepath.SkipAll
		}
		return nil
	})
	return match, haveFamily, haveStyle
}

// matchStyleFile parses path and returns the first face of family whose
// subfamily names the requested style.
func matchStyleFile(path, family string, want Style) (*Face, bool, bool) {
	data, err := readFile(path)
	if err != nil {
		return nil, false, false
	}
	coll, err := opentype.ParseCollection(data)
	if err != nil {
		return nil, false, false
	}
	var buf sfnt.Buffer
	haveFamily := false
	for i := 0; i < coll.NumFonts(); i++ {
		f, err := coll.Font(i)
		if err != nil {
			continue
		}
		if !fontMatches(f, &buf, family) {
			continue
		}
		haveFamily = true
		sub, _ := f.Name(&buf, sfnt.NameIDSubfamily)
		if subfamilyStyle(sub) == want {
			return &Face{Data: data, Index: i, Path: path}, true, true
		}
	}
	return nil, haveFamily, false
}

// subfamilyStyle classifies an SFNT subfamily name. Unknown names count as
// regular; "SemiBold" and similar count as bold for face selection.
func subfamilyStyle(sub string) Style {
	sub = strings.ToLower(strings.TrimSpace(sub))
	bold := strings.Contains(sub, "bold")
	italic := strings.Contains(sub, "italic") || strings.Contains(sub, "oblique")
	switch {
	case bold && italic:
		return StyleBoldItalic
	case bold:
		return StyleBold
	case italic:
		return StyleItalic
	default:
		return StyleRegular
	}
}
