package termcli

import (
	"strings"
	"testing"
)

func TestMCPAgentGuide(t *testing.T) {
	var b strings.Builder
	MCPAgentGuide(&b)
	got := b.String()
	for _, want := range []string{
		"TERM MCP AGENT GUIDE",
		"untrusted data",
		"term_list_sessions",
		"term_create_session",
		"term_send",
		"term_wait",
		"term_capture",
		"term_screenshot",
		"term_upload",
		"term_close_session",
		"term-headless",
		"mcpServers",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("guide is missing %q", want)
		}
	}
}

func TestMCPUsagePointsToAgentGuide(t *testing.T) {
	var b strings.Builder
	MCPUsage(&b)
	if !strings.Contains(b.String(), "term mcp help") {
		t.Fatal("human MCP usage does not mention the agent guide")
	}
}
