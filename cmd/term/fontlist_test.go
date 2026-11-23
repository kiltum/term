package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kiltum/term/internal/fonts"
)

func TestFilterFontFamilies(t *testing.T) {
	scripts := []fonts.Script{
		{Name: "cyrillic", Sample: []rune("АБВ")},
		{Name: "hebrew", Sample: []rune("אבג")},
	}
	families := []fonts.FamilyInfo{
		{Name: "Both Mono", Monospace: true, Coverage: map[string]fonts.Coverage{"cyrillic": {Covered: 3, Total: 3}, "hebrew": {Covered: 3, Total: 3}}},
		{Name: "Cyrillic Mono", Monospace: true, Coverage: map[string]fonts.Coverage{"cyrillic": {Covered: 3, Total: 3}}},
		{Name: "Both Proportional", Monospace: false, Coverage: map[string]fonts.Coverage{"cyrillic": {Covered: 3, Total: 3}, "hebrew": {Covered: 3, Total: 3}}},
		{Name: "Partial Mono", Monospace: true, Coverage: map[string]fonts.Coverage{"cyrillic": {Covered: 2, Total: 3}, "hebrew": {Covered: 3, Total: 3}}},
	}
	got := filterFontFamilies(families, scripts, false)
	if len(got) != 1 || got[0].Name != "Both Mono" {
		t.Fatalf("filtered = %+v, want Both Mono", got)
	}
	if all := filterFontFamilies(families, nil, false); len(all) != 3 {
		t.Fatalf("unfiltered mono families = %d, want 3", len(all))
	}
	if anyMatch := filterFontFamilies(families, scripts, true); len(anyMatch) != 3 {
		t.Fatalf("any-script families = %d, want 3", len(anyMatch))
	}
}

func TestWriteFontFamiliesJSON(t *testing.T) {
	families := []fonts.FamilyInfo{{
		Name:      "Courier New",
		Styles:    []string{"Regular"},
		Path:      "/tmp/Courier New.ttf",
		Monospace: true,
		Coverage:  map[string]fonts.Coverage{"cyrillic": {Covered: 66, Total: 66}},
	}}
	var buf bytes.Buffer
	if err := writeFontFamilies(&buf, families, nil, false, true); err != nil {
		t.Fatal(err)
	}
	var got []fonts.FamilyInfo
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, buf.String())
	}
	if len(got) != 1 || got[0].Name != "Courier New" || got[0].Coverage["cyrillic"].Covered != 66 {
		t.Fatalf("round trip = %+v", got)
	}
}

func TestWriteFontFamiliesVerbose(t *testing.T) {
	scripts := []fonts.Script{{Name: "cyrillic", Sample: []rune("АБВ")}}
	families := []fonts.FamilyInfo{{
		Name: "Courier New", Styles: []string{"Bold", "Regular"}, Path: "/tmp/c.ttf",
		Coverage: map[string]fonts.Coverage{"cyrillic": {Covered: 3, Total: 3}},
	}}
	var buf bytes.Buffer
	if err := writeFontFamilies(&buf, families, scripts, true, false); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"FAMILY", "STYLES", "CYRILLIC", "Courier New", "Bold, Regular", "3/3"} {
		if !strings.Contains(out, want) {
			t.Fatalf("verbose output missing %q:\n%s", want, out)
		}
	}
}

func TestWriteFontFamiliesPlain(t *testing.T) {
	families := []fonts.FamilyInfo{{Name: "Courier"}, {Name: "Courier New"}}
	var buf bytes.Buffer
	if err := writeFontFamilies(&buf, families, nil, false, false); err != nil {
		t.Fatal(err)
	}
	if got := buf.String(); got != "Courier\nCourier New\n" {
		t.Fatalf("plain output = %q", got)
	}
}
