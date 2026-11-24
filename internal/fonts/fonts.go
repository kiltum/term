// Package fonts locates and loads font files for the terminal renderer.
//
// It scans the platform's installed font directories for a family name or
// loads an explicit file supplied by the user. Resolution happens once at
// startup; nothing is cached between calls. The package has no UI dependency:
// it only reads files and parses their SFNT metadata.
package fonts

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
)

// maxFileSize is the largest font file Resolve will read. Font files are
// normally a few hundred kilobytes; the cap bounds the memory a malformed or
// hostile file can make the terminal allocate at startup.
const maxFileSize = 64 << 20

// maxSearchDepth bounds directory recursion below each search root. Installed
// font trees are shallow; the limit keeps a pathological tree from making
// startup scan for an unbounded time.
const maxSearchDepth = 8

// Face is a resolved font: the raw file bytes plus the index of the face
// inside a TTC/OTC collection. Index is zero for a single-font file. Path is
// set when the face came from a file (it lets fallback resolution deduplicate
// the same face).
type Face struct {
	Data  []byte
	Index int
	Path  string
}

// Resolve loads a font either from an explicit file or by family name.
//
// If file is non-empty it is read from disk (regardless of family), capped at
// 64 MiB, and validated as a font; index selects a face inside a collection
// and must be in range. Paths may be absolute or relative to the working
// directory. Symlinks are followed.
//
// If file is empty, family is searched in the platform's installed font
// directories (see DefaultDirs) and index must be zero. The match is
// case-insensitive against the family, full and PostScript names, preferring a
// regular face.
//
// If both are empty, Resolve returns an error.
func Resolve(family, file string, index int) (Face, error) {
	if file != "" {
		if index < 0 {
			return Face{}, fmt.Errorf("fonts: font index %d is negative", index)
		}
		data, err := readFile(file)
		if err != nil {
			return Face{}, err
		}
		if err := validate(data, index); err != nil {
			return Face{}, fmt.Errorf("fonts: %s: %w", file, err)
		}
		return Face{Data: data, Index: index, Path: file}, nil
	}
	if family == "" {
		return Face{}, errors.New("fonts: no font family or font file specified")
	}
	if index != 0 {
		return Face{}, fmt.Errorf("fonts: font index %d requires a font file", index)
	}
	return ResolveDirs(family, DefaultDirs())
}

// ResolveDirs searches dirs for a font family. It is Resolve's family path
// with the directory list made explicit, which lets callers and tests supply
// their own roots. Directories are searched in the given order; within each,
// entries are visited lexicographically (row-major across the list) and the
// tree is walked to maxSearchDepth levels.
//
// A face matches when its family, full or PostScript name equals family
// ignoring case and surrounding space. A face whose subfamily contains
// "Regular", "Book" or "Normal", or whose subfamily is absent, is preferred;
// otherwise the first match in search order wins.
//
// The returned error names the family and every directory that was searched.
func ResolveDirs(family string, dirs []string) (Face, error) {
	family = strings.TrimSpace(family)
	if family == "" {
		return Face{}, errors.New("fonts: empty font family")
	}
	if sameDirs(dirs) {
		return resolveDefaultFamily(family)
	}

	var first Face
	haveFirst := false
	searched := make([]string, 0, len(dirs))

	for _, dir := range dirs {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		searched = append(searched, dir)

		match, regular := searchDir(dir, family)
		if match == nil {
			continue
		}
		if regular {
			return *match, nil
		}
		if !haveFirst {
			first = *match
			haveFirst = true
		}
	}

	if haveFirst {
		return first, nil
	}
	if len(searched) == 0 {
		return Face{}, fmt.Errorf("fonts: family %q not found: no font directories specified", family)
	}
	return Face{}, fmt.Errorf("fonts: family %q not found in %s", family, strings.Join(searched, ", "))
}

// Fallbacks returns the ordered fallback faces for glyphs the primary font
// lacks. Families in extra are resolved first and an unknown family is an
// error, so a typo in fallback-fonts is visible at startup. When useDefaults
// is set the platform's built-in list follows, with missing files skipped.
func Fallbacks(extra []string, useDefaults bool) ([]Face, error) {
	var out []Face
	seen := make(map[string]bool)
	add := func(f Face) {
		key := f.Path + "#" + fmt.Sprint(f.Index)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, f)
	}
	for _, family := range extra {
		face, err := ResolveDirs(family, DefaultDirs())
		if err != nil {
			return nil, fmt.Errorf("fonts: fallback %q: %w", family, err)
		}
		add(face)
	}
	if useDefaults {
		for _, face := range defaultFallbackFaces() {
			add(face)
		}
	}
	return out, nil
}

// defaultFallbackFaces returns a small, ordered set of installed fonts that
// covers the gaps users hit most often: Latin Extended/IPA (Menlo), math
// alphanumerics (STIX Two Math), symbols (Apple Symbols) and CJK (Hiragino
// Sans). Missing files are skipped, so this also works on trimmed systems.
func defaultFallbackFaces() []Face {
	if runtime.GOOS != "darwin" {
		var out []Face
		for _, family := range []string{
			"DejaVu Sans", "Noto Sans", "Liberation Sans", "Noto Sans CJK SC",
		} {
			if face, err := ResolveDirs(family, DefaultDirs()); err == nil {
				out = append(out, face)
			}
		}
		return out
	}

	specs := []struct {
		path  string
		index int
	}{
		{"/System/Library/Fonts/Menlo.ttc", 0},
		{"/System/Library/Fonts/Supplemental/STIXTwoMath.otf", 0},
		{"/System/Library/Fonts/Apple Symbols.ttf", 0},
		{"/System/Library/Fonts/ヒラギノ角ゴシック W3.ttc", 0},
	}
	var out []Face
	for _, spec := range specs {
		data, err := readFile(spec.path)
		if err != nil {
			continue
		}
		if err := validate(data, spec.index); err != nil {
			continue
		}
		out = append(out, Face{Data: data, Index: spec.index, Path: spec.path})
	}
	return out
}

// DefaultDirs returns the platform's font directories in search order.
// Missing directories are ignored by ResolveDirs.
func DefaultDirs() []string {
	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "darwin":
		dirs := []string{
			"/System/Library/Fonts",
			"/System/Library/Fonts/Supplemental",
			"/Library/Fonts",
		}
		if home != "" {
			dirs = append(dirs, filepath.Join(home, "Library", "Fonts"))
		}
		return dirs
	default:
		dirs := []string{
			"/usr/share/fonts",
			"/usr/local/share/fonts",
		}
		if home != "" {
			dirs = append(dirs,
				filepath.Join(home, ".local", "share", "fonts"),
				filepath.Join(home, ".fonts"),
			)
		}
		return dirs
	}
}

// searchDir walks one root and returns the first match plus whether it is a
// regular face. It stops as soon as a regular face is found; otherwise it
// returns the first matching face in walk order.
func searchDir(root, family string) (*Face, bool) {
	var (
		first   Face
		haveAny bool
		haveReg bool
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

		face, isRegular := matchFile(path, family)
		if face == nil {
			return nil
		}
		if isRegular {
			first = *face
			haveReg = true
			return filepath.SkipAll
		}
		if !haveAny {
			first = *face
			haveAny = true
		}
		return nil
	})

	if haveReg {
		return &first, true
	}
	if haveAny {
		return &first, false
	}
	return nil, false
}

// depthBelow reports how many path components separate path from root.
func depthBelow(root, path string) int {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." {
		return 0
	}
	return len(strings.Split(rel, string(filepath.Separator)))
}

// matchFile parses path and returns the first matching face, preferring a
// regular face within the same collection.
func matchFile(path, family string) (*Face, bool) {
	data, err := readFile(path)
	if err != nil {
		return nil, false
	}
	coll, err := opentype.ParseCollection(data)
	if err != nil {
		return nil, false // not a font, or not one this parser supports
	}

	var (
		first   Face
		haveAny bool
		buf     sfnt.Buffer
	)
	for i := 0; i < coll.NumFonts(); i++ {
		f, err := coll.Font(i)
		if err != nil {
			continue
		}
		if !fontMatches(f, &buf, family) {
			continue
		}
		face := Face{Data: data, Index: i, Path: path}
		if isRegular(f, &buf) {
			return &face, true
		}
		if !haveAny {
			first = face
			haveAny = true
		}
	}
	if haveAny {
		return &first, false
	}
	return nil, false
}

// fontMatches compares family against the names a user is likely to type.
func fontMatches(f *sfnt.Font, buf *sfnt.Buffer, family string) bool {
	for _, id := range [...]sfnt.NameID{
		sfnt.NameIDFamily,
		sfnt.NameIDFull,
		sfnt.NameIDPostScript,
	} {
		name, err := f.Name(buf, id)
		if err != nil {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(name), family) {
			return true
		}
	}
	return false
}

// isRegular reports whether the face is a regular weight. A missing subfamily
// name is treated as regular.
func isRegular(f *sfnt.Font, buf *sfnt.Buffer) bool {
	sub, err := f.Name(buf, sfnt.NameIDSubfamily)
	if err != nil {
		return true
	}
	sub = strings.ToLower(strings.TrimSpace(sub))
	if sub == "" {
		return true
	}
	for _, marker := range [...]string{"regular", "book", "normal"} {
		if strings.Contains(sub, marker) {
			return true
		}
	}
	return false
}

// isFontFile reports whether name has one of the SFNT extensions the scanner
// considers.
func isFontFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".ttf", ".otf", ".ttc", ".otc":
		return true
	}
	return false
}

// readFile reads a regular file of non-zero size, capped at maxFileSize.
func readFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("fonts: %w", err)
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("fonts: %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("fonts: %s: not a regular file", path)
	}
	if info.Size() <= 0 {
		return nil, fmt.Errorf("fonts: %s: empty file", path)
	}
	if info.Size() > maxFileSize {
		return nil, fmt.Errorf("fonts: %s: file is %d bytes, limit is %d", path, info.Size(), maxFileSize)
	}

	data, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil {
		return nil, fmt.Errorf("fonts: %s: %w", path, err)
	}
	if len(data) > maxFileSize {
		return nil, fmt.Errorf("fonts: %s: file grew past the %d-byte limit", path, maxFileSize)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("fonts: %s: empty file", path)
	}
	return data, nil
}

// validate parses data and checks that index addresses one of its faces.
func validate(data []byte, index int) error {
	if len(data) == 0 {
		return errors.New("empty font data")
	}
	coll, err := opentype.ParseCollection(data)
	if err != nil {
		return fmt.Errorf("unsupported or malformed font: %w", err)
	}
	if index < 0 || index >= coll.NumFonts() {
		return fmt.Errorf("font index %d out of range (%d face(s))", index, coll.NumFonts())
	}
	return nil
}
