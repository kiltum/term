package main

import (
	"os"
	"testing"

	"github.com/kiltum/term/internal/config"
	"github.com/kiltum/term/internal/fonts"
	"github.com/kiltum/term/vt"
)

func TestApplyCLIFontSizeValidates(t *testing.T) {
	cfg := config.Default()
	if err := applyCLIFontSize(&cfg, 100000); err == nil {
		t.Fatal("an out-of-range -font-size was accepted")
	}
	cfg = config.Default()
	if err := applyCLIFontSize(&cfg, 0); err != nil {
		t.Fatalf("no override failed validation: %v", err)
	}
	if cfg.FontSize != config.DefaultFontSize {
		t.Fatalf("font size = %d after a zero override", cfg.FontSize)
	}
	if err := applyCLIFontSize(&cfg, 18); err != nil || cfg.FontSize != 18 {
		t.Fatalf("override = %d, err = %v", cfg.FontSize, err)
	}
}

func TestCursorStyle(t *testing.T) {
	cases := map[string]vt.CursorStyle{
		"block":     vt.CursorBlock,
		"bar":       vt.CursorBar,
		"underline": vt.CursorUnderline,
		"":          vt.CursorBlock,
	}
	for name, want := range cases {
		if got := cursorStyle(name); got != want {
			t.Errorf("cursorStyle(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestConfigDir(t *testing.T) {
	if got := configDir("/tmp/x/config.toml"); got != "/tmp/x" {
		t.Fatalf("configDir = %q", got)
	}
	if got := configDir(""); got == "" {
		t.Fatal("default configDir is empty")
	}
}

func TestResolveFontDefaultsToEmbedded(t *testing.T) {
	face, err := resolveFont(config.Default(), "")
	if err != nil {
		t.Fatalf("resolveFont(default): %v", err)
	}
	if face.Data != nil || face.Index != 0 {
		t.Fatalf("default face = %+v, want the embedded font", face)
	}
}

// TestBuildReloadOptionsMatchesStartup keeps the reload path resolving the same
// fonts, bindings and colors as a fresh window.
func TestBuildOptionsRejectsBadKeybinding(t *testing.T) {
	cfg := config.Default()
	cfg.Keybindings = map[string]any{"cmd+x": "explode"}
	if _, err := buildUIOptions(cfg, ""); err == nil {
		t.Fatal("buildUIOptions accepted an invalid action")
	}
}

func TestResolveStyleFonts(t *testing.T) {
	if _, err := os.Stat("/System/Library/Fonts/Menlo.ttc"); err != nil {
		t.Skip("Menlo is not installed")
	}
	cfg := config.Default()
	cfg.FontFamily = "Menlo"
	res, err := resolveUISettings(cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	for name, face := range map[string]fonts.Face{
		"bold":        res.fontBold,
		"italic":      res.fontItalic,
		"bold-italic": res.fontBoldItalic,
	} {
		if len(face.Data) == 0 {
			t.Fatalf("%s face was not inferred from Menlo", name)
		}
	}

	cfg.FontFamilyBold = "Definitely Not Installed"
	if _, err := resolveUISettings(cfg, ""); err == nil {
		t.Fatal("an unknown explicit style family was accepted")
	}
}
