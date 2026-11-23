package main

import (
	"errors"
	"flag"
	"fmt"
	"testing"
)

// TestSubcommandErrorTreatsHelpAsSuccess pins the headless CLI behavior: a
// subcommand's -h/--help has already printed usage and must not exit 1.
func TestSubcommandErrorTreatsHelpAsSuccess(t *testing.T) {
	if err := subcommandError(flag.ErrHelp); err != nil {
		t.Fatalf("flag.ErrHelp = %v, want nil", err)
	}
	if err := subcommandError(fmt.Errorf("ctl: %w", flag.ErrHelp)); err != nil {
		t.Fatalf("wrapped flag.ErrHelp = %v, want nil", err)
	}
	if err := subcommandError(errors.New("boom")); err == nil {
		t.Fatal("a real error was swallowed")
	}
}
