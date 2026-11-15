package ui

import (
	"testing"

	"gioui.org/io/key"

	"github.com/kiltum/term/vt"
)

func TestLinkAtDocument(t *testing.T) {
	sc := vt.New(8, 2)
	sc.Write([]byte("\x1b]8;;https://example.com/path\x07X\x1b]8;;\x07"))
	if got, ok := linkAtDocument(sc, 0, 0); !ok || got != "https://example.com/path" {
		t.Fatalf("link = %q, %t", got, ok)
	}
	if _, ok := linkAtDocument(sc, 0, 1); ok {
		t.Fatal("plain cell reported a link")
	}
	if _, ok := linkAtDocument(sc, 1, 0); ok {
		t.Fatal("out-of-range row reported a link")
	}
}

func TestLinkAtDocumentRejectsDisallowedScheme(t *testing.T) {
	sc := vt.New(8, 2)
	sc.Write([]byte("\x1b]8;;javascript:alert(1)\x07X\x1b]8;;\x07"))
	if _, ok := linkAtDocument(sc, 0, 0); ok {
		t.Fatal("disallowed scheme was stored as a link")
	}
}

func TestLinkClickModifier(t *testing.T) {
	// The macOS command key activates a link even while an application is
	// receiving mouse reports; Command is never forwarded to the child.
	if !linkClick(key.ModCommand, false) || !linkClick(key.ModCommand, true) {
		t.Fatal("Command-click did not activate a link")
	}
	// Where the platform shortcut is Ctrl, a mouse-aware TUI keeps the chord.
	if key.ModShortcut == key.ModCtrl {
		if linkClick(key.ModCtrl, false) {
			t.Fatal("Ctrl-click was stolen from a mouse-reporting application")
		}
		if !linkClick(key.ModCtrl, true) {
			t.Fatal("Ctrl-click did not activate a link without mouse reporting")
		}
	}
	if linkClick(0, true) {
		t.Fatal("an unmodified click activated a link")
	}
}
