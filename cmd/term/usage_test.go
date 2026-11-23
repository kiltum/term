package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestMainUsageCoversCommands(t *testing.T) {
	var buf bytes.Buffer
	mainUsage(&buf)
	text := buf.String()
	for _, want := range []string{
		"term attach", "term ls", "term rename", "term ctl", "term mcp", "term icat",
		"term help", "TERM_DEBUG", "Examples:",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("main usage missing %q", want)
		}
	}
}

func TestCommandUsage(t *testing.T) {
	single := func() string {
		var buf bytes.Buffer
		if !commandUsage("ctl", &buf) {
			t.Fatal("commandUsage(ctl) returned false")
		}
		return buf.String()
	}()
	if !strings.Contains(single, "term ctl") || !strings.Contains(single, "capture") ||
		!strings.Contains(single, "wait") || !strings.Contains(single, "close") {
		t.Fatalf("ctl usage = %s", single)
	}
	var rename bytes.Buffer
	if !commandUsage("rename", &rename) || !strings.Contains(rename.String(), "term rename") {
		t.Fatalf("rename usage = %s", rename.String())
	}
	var cp bytes.Buffer
	if !commandUsage("cp", &cp) || !strings.Contains(cp.String(), "term cp") || !strings.Contains(cp.String(), ":path") {
		t.Fatalf("cp usage = %s", cp.String())
	}
	var buf bytes.Buffer
	if commandUsage("nope", &buf) {
		t.Fatal("commandUsage accepted an unknown command")
	}
}
