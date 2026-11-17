package fonts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
)

// writeFont writes the embedded Go Mono font under dir/name and returns the
// path. The bytes are a real TTF, so name lookups and validation exercise the
// production parser.
func writeFont(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, gomono.TTF, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// familyOf parses a resolved face and returns its family name.
func familyOf(t *testing.T, face Face) string {
	t.Helper()
	coll, err := opentype.ParseCollection(face.Data)
	if err != nil {
		t.Fatalf("resolved data does not parse: %v", err)
	}
	f, err := coll.Font(face.Index)
	if err != nil {
		t.Fatalf("resolved index %d: %v", face.Index, err)
	}
	var buf sfnt.Buffer
	name, err := f.Name(&buf, sfnt.NameIDFamily)
	if err != nil {
		t.Fatalf("family name: %v", err)
	}
	return name
}

func TestResolveFile(t *testing.T) {
	dir := t.TempDir()
	path := writeFont(t, dir, "gomono.ttf")

	face, err := Resolve("", path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if face.Index != 0 {
		t.Fatalf("index = %d, want 0", face.Index)
	}
	if len(face.Data) != len(gomono.TTF) {
		t.Fatalf("data length = %d, want %d", len(face.Data), len(gomono.TTF))
	}
	if got := familyOf(t, face); got != "Go Mono" {
		t.Fatalf("family = %q, want Go Mono", got)
	}
}

func TestResolveFileRelativePath(t *testing.T) {
	dir := t.TempDir()
	writeFont(t, dir, "gomono.ttf")

	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Chdir(old); err != nil {
			t.Fatalf("restore working directory: %v", err)
		}
	}()

	face, err := Resolve("", "gomono.ttf", 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := familyOf(t, face); got != "Go Mono" {
		t.Fatalf("family = %q, want Go Mono", got)
	}
}

func TestResolveFileIndexBounds(t *testing.T) {
	path := writeFont(t, t.TempDir(), "gomono.ttf") // a single-face font

	for _, index := range []int{-1, 1, 9} {
		if _, err := Resolve("", path, index); err == nil {
			t.Fatalf("index %d: expected an error", index)
		}
	}
}

func TestResolveDirsFamilyMatches(t *testing.T) {
	root := t.TempDir()
	writeFont(t, filepath.Join(root, "nested"), "gomono.ttf")

	for _, family := range []string{"Go Mono", "go mono", "GO MONO", "GoMono", "  Go Mono  "} {
		face, err := ResolveDirs(family, []string{root})
		if err != nil {
			t.Fatalf("%q: %v", family, err)
		}
		if face.Index != 0 {
			t.Fatalf("%q: index = %d, want 0", family, face.Index)
		}
		if got := familyOf(t, face); got != "Go Mono" {
			t.Fatalf("%q: family = %q", family, got)
		}
	}
}

func TestResolveDirsSkipsHiddenAndWrongExtension(t *testing.T) {
	root := t.TempDir()
	writeFont(t, filepath.Join(root, ".hidden"), "gomono.ttf")
	writeFont(t, filepath.Join(root, "visible"), "gomono.notafont")

	if _, err := ResolveDirs("Go Mono", []string{root}); err == nil {
		t.Fatal("expected hidden/wrong-extension fonts to be ignored")
	}
}

func TestResolveDirsMissingFamilyNamesSearchedDirs(t *testing.T) {
	root := t.TempDir()
	_, err := ResolveDirs("Definitely Not Installed", []string{root})
	if err == nil {
		t.Fatal("expected an error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "Definitely Not Installed") {
		t.Fatalf("error does not name the family: %v", err)
	}
	if !strings.Contains(msg, root) {
		t.Fatalf("error does not name the searched directory: %v", err)
	}
}

func TestResolveDirsIgnoresMissingRoots(t *testing.T) {
	root := t.TempDir()
	writeFont(t, root, "gomono.ttf")

	face, err := ResolveDirs("Go Mono", []string{
		filepath.Join(root, "does-not-exist"),
		"",
		root,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := familyOf(t, face); got != "Go Mono" {
		t.Fatalf("family = %q", got)
	}
}

func TestResolveMalformedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "broken.ttf")
	if err := os.WriteFile(path, []byte("this is not a font"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve("", path, 0); err == nil {
		t.Fatal("expected a parse error")
	}
}

func TestResolveEmptyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.ttf")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve("", path, 0); err == nil {
		t.Fatal("expected an error for an empty file")
	}
}

func TestResolveSizeCap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "huge.ttf")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// Sparse file: fast to create, valid for the stat-based size check.
	if err := f.Truncate(maxFileSize + 1); err != nil {
		t.Fatal(err)
	}

	_, err = Resolve("", path, 0)
	if err == nil {
		t.Fatal("expected a size-limit error")
	}
	if !strings.Contains(err.Error(), "limit") {
		t.Fatalf("error does not mention the limit: %v", err)
	}
}

func TestResolveNoArguments(t *testing.T) {
	if _, err := Resolve("", "", 0); err == nil {
		t.Fatal("expected an error")
	}
}

func TestResolveFamilyRejectsIndex(t *testing.T) {
	if _, err := Resolve("Go Mono", "", 1); err == nil {
		t.Fatal("expected an error for a family lookup with an index")
	}
}

func TestResolveFamilyIgnoredWhenFileSet(t *testing.T) {
	path := writeFont(t, t.TempDir(), "gomono.ttf")
	// A family name does not disable the file+index path; the file wins.
	face, err := Resolve("Some Other Family", path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := familyOf(t, face); got != "Go Mono" {
		t.Fatalf("family = %q, want Go Mono", got)
	}
}

func TestSubfamilyStyle(t *testing.T) {
	cases := map[string]Style{
		"":                StyleRegular,
		"Regular":         StyleRegular,
		"Bold":            StyleBold,
		"SemiBold":        StyleBold,
		"Italic":          StyleItalic,
		"Oblique":         StyleItalic,
		"Bold Italic":     StyleBoldItalic,
		"BoldOblique":     StyleBoldItalic,
		"Condensed Light": StyleRegular,
	}
	for sub, want := range cases {
		if got := subfamilyStyle(sub); got != want {
			t.Errorf("subfamilyStyle(%q) = %v, want %v", sub, got, want)
		}
	}
}

func TestResolveStyleMissingFaceIsNotAnError(t *testing.T) {
	root := t.TempDir()
	writeFont(t, root, "gomono.ttf") // Go Mono has only a regular face here.

	if _, found, err := ResolveDirsStyle("Go Mono", StyleBold, []string{root}); err != nil || found {
		t.Fatalf("bold Go Mono = found %v, err %v; want no face and no error", found, err)
	}
	if _, _, err := ResolveDirsStyle("Definitely Not Installed", StyleBold, []string{root}); err == nil {
		t.Fatal("an unknown family was accepted")
	}
}

func TestResolveStyleInstalledMenloFaces(t *testing.T) {
	if _, err := os.Stat("/System/Library/Fonts/Menlo.ttc"); err != nil {
		t.Skip("Menlo is not installed")
	}
	for _, style := range []Style{StyleBold, StyleItalic, StyleBoldItalic} {
		face, found, err := ResolveStyle("Menlo", "", 0, style)
		if err != nil {
			t.Fatalf("%v: %v", style, err)
		}
		if !found {
			t.Fatalf("%v: Menlo style face not found", style)
		}
		if face.Index < 0 || len(face.Data) == 0 {
			t.Fatalf("%v: invalid face %+v", style, face)
		}
	}
}
