package termcli

import (
	"flag"
	"reflect"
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
