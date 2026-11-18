package session

import (
	"strings"
	"testing"
)

func TestMergeEnvLastWins(t *testing.T) {
	// An explicit override (ctl -env, MCP env) is appended after the inherited
	// environment; the child must see the override, not the first match.
	env := mergeEnv([]string{"PATH=/bin", "HOME=/u", "PATH=/opt/bin"})
	joined := strings.Join(env, "\n")
	if strings.Count(joined, "PATH=") != 1 {
		t.Fatalf("duplicate PATH entries:\n%s", joined)
	}
	if !strings.Contains(joined, "PATH=/opt/bin") {
		t.Fatalf("override lost:\n%s", joined)
	}
}
