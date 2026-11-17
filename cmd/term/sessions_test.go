package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/kiltum/term/internal/protocol"
)

func TestParseSessionID(t *testing.T) {
	if id, err := parseSessionID("42"); err != nil || id != 42 {
		t.Fatalf("parseSessionID(42) = %d, %v", id, err)
	}
	if id, err := parseSessionID(" 7 "); err != nil || id != 7 {
		t.Fatalf("parseSessionID( 7 ) = %d, %v", id, err)
	}
	for _, bad := range []string{"", "  ", "0", "-1", "abc", "1x", "18446744073709551616"} {
		if _, err := parseSessionID(bad); err == nil {
			t.Errorf("parseSessionID(%q) succeeded, want error", bad)
		}
	}
}

func TestWriteSessionTable(t *testing.T) {
	var buf bytes.Buffer
	err := writeSessionTable(&buf, []protocol.SessionSummary{
		{ID: 1, Tabs: 1, Panes: 1},
		{ID: 2, Name: "build", Tabs: 2, Panes: 3, Controllers: 1},
	})
	if err != nil {
		t.Fatalf("writeSessionTable: %v", err)
	}
	got := buf.String()
	for _, want := range []string{"ID", "TABS", "PANES", "STATUS"} {
		if !strings.Contains(got, want) {
			t.Errorf("header missing %q:\n%s", want, got)
		}
	}
	for _, want := range []string{"1  1  1  free", "2  2  3  attached"} {
		if !strings.Contains(strings.Join(strings.Fields(got), " "), strings.Join(strings.Fields(want), " ")) {
			// Compare token runs so tabwriter spacing differences do not matter.
			t.Errorf("row %q missing:\n%s", want, got)
		}
	}
}
