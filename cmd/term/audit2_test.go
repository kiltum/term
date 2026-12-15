package main

import (
	"testing"

	"github.com/kiltum/term/internal/config"
	"github.com/kiltum/term/vt"
)

func TestApplyCLIFontSizeRejectsNegative(t *testing.T) {
	cfg := config.Default()
	before := cfg.FontSize
	if err := applyCLIFontSize(&cfg, -1); err == nil {
		t.Fatal("negative -font-size was accepted")
	}
	if cfg.FontSize != before {
		t.Fatalf("font size changed to %d", cfg.FontSize)
	}
}

func TestBuildUIOptionsMapsBroadcast(t *testing.T) {
	cfg := config.Default()
	cfg.Broadcast.Color = "#112233"
	cfg.Broadcast.Width = 3
	ui, err := buildUIOptions(cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	if ui.BroadcastBorderWidth != 3 {
		t.Fatalf("broadcast width = %v, want 3", ui.BroadcastBorderWidth)
	}
	if ui.BroadcastBorderColor != vt.RGBColor(0x11, 0x22, 0x33) {
		t.Fatalf("broadcast color = %v", ui.BroadcastBorderColor)
	}
	cfg.Broadcast.Color = ""
	ui, err = buildUIOptions(cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	if ui.BroadcastBorderColor != (vt.Color{}) {
		t.Fatalf("empty broadcast color = %v, want zero for red fallback", ui.BroadcastBorderColor)
	}
}
