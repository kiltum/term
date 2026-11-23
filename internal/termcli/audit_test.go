package termcli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/vt"
)

// TestSafeTextSanitizesWithoutPanic pins the sanitized-length truncation: a
// field made mostly of bidi and control runes leaves one glyph, and slicing the
// raw rune count used to panic.
func TestSafeTextSanitizesWithoutPanic(t *testing.T) {
	filler := strings.Repeat("\u202e\x1b\x07", 40) + "x"
	if got := safeText(filler, 10); got != "x" {
		t.Fatalf("sanitized text = %q, want x", got)
	}
	long := strings.Repeat("y", 50)
	got := safeText(long, 10)
	if runes := []rune(got); len(runes) != 10 || !strings.HasSuffix(got, "…") {
		t.Fatalf("long text = %q", got)
	}
	exact := strings.Repeat("z", 10)
	if got := safeText(exact, 10); got != exact {
		t.Fatalf("exact-length text = %q, want unchanged", got)
	}
	if got := safeText("\x1b\x1b\x1b", 10); got != "-" {
		t.Fatalf("all-control text = %q, want -", got)
	}
}

// TestSessionTableSanitizesProgramKind pins the table path: Kind is terminal
// output and must not carry ESC or bidi controls into the listing.
func TestSessionTableSanitizesProgramKind(t *testing.T) {
	var buf bytes.Buffer
	err := writeSessionTable(&buf, []protocol.SessionSummary{{ID: 1, Tabs: 1, Panes: 1}}, nil,
		[]protocol.SessionProgram{{
			SessionID: 1, HasState: true, State: vt.ProgramBlocked,
			Kind: "a\x1b]0;pwn\x07b\u202e",
		}})
	if err != nil {
		t.Fatalf("writeSessionTable: %v", err)
	}
	out := buf.String()
	if strings.ContainsRune(out, 0x1b) || strings.ContainsRune(out, '‮') {
		t.Fatalf("unsanitized program kind reached the table:\n%s", out)
	}
	if !strings.Contains(out, "a]0;pwnb") {
		t.Fatalf("table lost the sanitized program row:\n%s", out)
	}
}
