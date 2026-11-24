package fonts

import (
	"path/filepath"
	"testing"
)

func TestIndexedFamilyAndStyle(t *testing.T) {
	dir := t.TempDir()
	writeFont(t, dir, "gomono.ttf")
	faces := buildFontIndex([]string{dir})
	if len(faces) == 0 {
		t.Fatal("index is empty")
	}
	face, err := resolveIndexedFamily(faces, "Go Mono")
	if err != nil {
		t.Fatal(err)
	}
	if got := familyOf(t, face); got != "Go Mono" {
		t.Fatalf("family = %q", got)
	}
	if _, found, err := resolveIndexedStyle(faces, "Go Mono", StyleBold); err != nil || found {
		t.Fatalf("bold lookup = found %v, err %v; want family with no bold face", found, err)
	}
	if _, found, err := resolveIndexedStyle(faces, "Go Mono", StyleRegular); err != nil || !found {
		t.Fatalf("regular lookup = found %v, err %v", found, err)
	}
	if _, err := resolveIndexedFamily(faces, "Missing Family"); err == nil {
		t.Fatal("missing family resolved")
	}
}

func TestSameDirs(t *testing.T) {
	if !sameDirs(DefaultDirs()) {
		t.Fatal("DefaultDirs should be recognized")
	}
	if sameDirs([]string{filepath.Join(t.TempDir(), "fonts")}) {
		t.Fatal("custom dirs recognized as default")
	}
}
