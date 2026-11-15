package ui

import (
	"testing"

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
