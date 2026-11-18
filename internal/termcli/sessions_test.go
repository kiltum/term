package termcli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/kiltum/term/internal/protocol"
)

func TestParseSessionID(t *testing.T) {
	if id, err := ParseSessionID("42"); err != nil || id != 42 {
		t.Fatalf("ParseSessionID(42) = %d, %v", id, err)
	}
	if id, err := ParseSessionID(" 7 "); err != nil || id != 7 {
		t.Fatalf("ParseSessionID( 7 ) = %d, %v", id, err)
	}
	for _, bad := range []string{"", "  ", "0", "-1", "abc", "1x", "18446744073709551616"} {
		if _, err := ParseSessionID(bad); err == nil {
			t.Errorf("ParseSessionID(%q) succeeded, want error", bad)
		}
	}
}

func TestWriteSessionTable(t *testing.T) {
	var buf bytes.Buffer
	err := writeSessionTable(&buf, []protocol.SessionSummary{
		{ID: 1, Tabs: 1, Panes: 1},
		{ID: 2, Name: "build", Tabs: 2, Panes: 3, Controllers: 1},
	}, []protocol.SessionMeta{
		{Summary: protocol.SessionSummary{ID: 1}, Title: "vim ~/src", CWD: "/home/me/src"},
		{Summary: protocol.SessionSummary{ID: 2, Name: "build"}, Title: "make", CWD: "/src/api"},
	})
	if err != nil {
		t.Fatalf("writeSessionTable: %v", err)
	}
	got := buf.String()
	for _, want := range []string{"ID", "NAME", "TITLE", "CWD", "STATUS"} {
		if !strings.Contains(got, want) {
			t.Errorf("header missing %q:\n%s", want, got)
		}
	}
	flat := strings.Join(strings.Fields(got), " ")
	for _, want := range []string{
		"1 - vim ~/src /home/me/src free",
		"2 build make /src/api attached",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("row %q missing:\n%s", want, got)
		}
	}
}

func TestSessionJSONIncludesMetadata(t *testing.T) {
	var buf bytes.Buffer
	err := writeSessionJSON(&buf, []protocol.SessionSummary{
		{ID: 2, Name: "build", Tabs: 2, Panes: 3, Controllers: 1},
	}, []protocol.SessionMeta{
		{Summary: protocol.SessionSummary{ID: 2, Name: "build"}, Title: "make", CWD: "/src/api"},
	})
	if err != nil {
		t.Fatalf("writeSessionJSON: %v", err)
	}
	got := buf.String()
	for _, want := range []string{`"id": 2`, `"name": "build"`, `"title": "make"`, `"cwd": "/src/api"`, `"status": "attached"`} {
		if !strings.Contains(got, want) {
			t.Errorf("JSON missing %q:\n%s", want, got)
		}
	}
}

func TestTableTextTruncates(t *testing.T) {
	if got := tableText("", 10); got != "-" {
		t.Fatalf("empty = %q", got)
	}
	if got := tableText("  hello  ", 10); got != "hello" {
		t.Fatalf("trimmed = %q", got)
	}
	got := tableText(strings.Repeat("x", 20), 10)
	if runes := []rune(got); len(runes) != 10 || !strings.HasSuffix(got, "…") {
		t.Fatalf("truncated = %q", got)
	}
}
