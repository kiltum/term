package fonts

import (
	"path/filepath"
	"testing"

	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
)

func script(t *testing.T, name string) Script {
	t.Helper()
	s, ok := ScriptByName(name)
	if !ok {
		t.Fatalf("script %q not found", name)
	}
	return s
}

func TestScriptsAndAliases(t *testing.T) {
	for _, name := range ScriptNames() {
		s, ok := ScriptByName(name)
		if !ok {
			t.Fatalf("ScriptNames contains %q but ScriptByName does not", name)
		}
		if len(s.Sample) == 0 {
			t.Fatalf("%s has an empty sample", name)
		}
	}
	for input, want := range map[string]string{
		"CYRILLIC": "cyrillic",
		"cyr":      "cyrillic",
		"ru":       "cyrillic",
		"he":       "hebrew",
		"Hebrew":   "hebrew",
		"deva":     "devanagari",
		"THAI":     "thai",
	} {
		if s, ok := ScriptByName(input); !ok || s.Name != want {
			t.Fatalf("ScriptByName(%q) = %q/%v, want %q", input, s.Name, ok, want)
		}
	}
	if _, ok := ScriptByName("cjk"); ok {
		t.Fatal("cjk is intentionally not a built-in sample")
	}
}

func TestListFindsMonospacedFamilyAndCoverage(t *testing.T) {
	dir := t.TempDir()
	path := writeFont(t, dir, "gomono.ttf")

	latin := script(t, "latin")
	hebrew := script(t, "hebrew")
	families, err := List(ListOptions{Dirs: []string{dir}, Scripts: []Script{latin, hebrew}})
	if err != nil {
		t.Fatal(err)
	}
	if len(families) != 1 {
		t.Fatalf("families = %d, want 1: %+v", len(families), families)
	}
	f := families[0]
	if f.Name != "Go Mono" {
		t.Fatalf("family = %q, want Go Mono", f.Name)
	}
	if !f.Monospace {
		t.Fatal("Go Mono should be detected as monospaced")
	}
	if f.Path != path || f.Index != 0 {
		t.Fatalf("face = %s#%d, want %s#0", f.Path, f.Index, path)
	}
	if got := f.Coverage["latin"]; got.Covered != got.Total || got.Total == 0 {
		t.Fatalf("latin coverage = %+v, want complete", got)
	}
	if got := f.Coverage["hebrew"]; got.Covered != 0 || got.Total == 0 {
		t.Fatalf("hebrew coverage = %+v, want 0 covered", got)
	}
	if len(f.Styles) == 0 {
		t.Fatal("styles are empty")
	}
}

func TestListDeduplicatesNestedRoots(t *testing.T) {
	root := t.TempDir()
	writeFont(t, root, "gomono.ttf")
	writeFont(t, filepath.Join(root, "nested"), "gomono-copy.ttf")

	families, err := List(ListOptions{Dirs: []string{root, filepath.Join(root, "nested")}})
	if err != nil {
		t.Fatal(err)
	}
	if len(families) != 1 {
		t.Fatalf("families = %d, want one deduplicated family", len(families))
	}
}

func TestCoverageDeduplicatesSampleRunes(t *testing.T) {
	dir := t.TempDir()
	path := writeFont(t, dir, "gomono.ttf")
	data, err := readFile(path)
	if err != nil {
		t.Fatal(err)
	}
	coll, err := opentype.ParseCollection(data)
	if err != nil {
		t.Fatal(err)
	}
	f, err := coll.Font(0)
	if err != nil {
		t.Fatal(err)
	}
	var buf sfnt.Buffer
	c := coverageOf(f, &buf, []rune("AA"))
	if c.Total != 1 || c.Covered != 1 {
		t.Fatalf("coverage = %+v, want one distinct covered rune", c)
	}
}
