package termcli

import (
	"flag"
	"reflect"
	"strings"
	"testing"
)

// TestParseCtlArgs pins the flag/positional interleaving: flags may appear
// after positionals, -- terminates flags, value flags consume their argument,
// and a bare "-" stays positional.
func TestParseCtlArgs(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	name := fs.String("name", "", "")
	force := fs.Bool("force", false, "")

	got, err := parseCtlArgs(fs, []string{"positional", "-name", "x", "more", "--force", "-name=y", "--", "-dashed", "cmd", "-"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{"positional", "more", "-dashed", "cmd", "-"}) {
		t.Fatalf("positionals = %v", got)
	}
	if *name != "y" {
		t.Fatalf("name = %q (last occurrence must win)", *name)
	}
	if !*force {
		t.Fatal("force flag was not applied")
	}
}

// TestSSHFlagOrderingHint pins the guidance for the flag-after---ssh mistake:
// --ssh consumes its host argument, so "-J" must precede it.
func TestSSHFlagOrderingHint(t *testing.T) {
	err := List([]string{"--ssh", "-J", "host"})
	if err == nil || !strings.Contains(err.Error(), "before --ssh") {
		t.Fatalf("List error = %v, want the ordering hint", err)
	}
}

func TestCtlNewRejectsBadGrid(t *testing.T) {
	if err := ctlNew([]string{"-cols", "0"}); err == nil {
		t.Fatal("cols=0 accepted")
	}
	if err := ctlNew([]string{"-rows", "0"}); err == nil {
		t.Fatal("rows=0 accepted")
	}
	if err := ctlNew([]string{"-cols", "100000"}); err == nil {
		t.Fatal("oversized cols accepted")
	}
}
