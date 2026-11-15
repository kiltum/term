package main

import (
	"errors"
	"os/exec"
	"reflect"
	"testing"

	"github.com/kiltum/term/internal/config"
	"github.com/kiltum/term/vt"
)

func TestShellCommand(t *testing.T) {
	t.Setenv("SHELL", "/bin/zsh")

	prog, args := shellCommand("echo hi", nil, config.Shell{})
	if prog != "/bin/sh" || !reflect.DeepEqual(args, []string{"-c", "echo hi"}) {
		t.Fatalf("-e = %q %v", prog, args)
	}

	// Remaining argv after -e runs directly with its arguments.
	prog, args = shellCommand("vim", []string{"file.txt", "-R"}, config.Shell{})
	if prog != "vim" || !reflect.DeepEqual(args, []string{"file.txt", "-R"}) {
		t.Fatalf("-e argv = %q %v", prog, args)
	}

	prog, args = shellCommand("", nil, config.Shell{})
	if prog != "/bin/zsh" || !reflect.DeepEqual(args, []string{"-l"}) {
		t.Fatalf("default shell = %q %v", prog, args)
	}

	prog, args = shellCommand("", nil, config.Shell{Program: "/bin/fish", Args: []string{"-C", "echo"}})
	if prog != "/bin/fish" || !reflect.DeepEqual(args, []string{"-C", "echo"}) {
		t.Fatalf("configured shell = %q %v", prog, args)
	}

	prog, args = shellCommand("", nil, config.Shell{Args: []string{"-i"}})
	if prog != "/bin/zsh" || !reflect.DeepEqual(args, []string{"-i"}) {
		t.Fatalf("default shell with args = %q %v", prog, args)
	}
}

// TestShellCommandArgsDoNotAlias ensures the caller's flag.Args() slice is
// copied, since the returned argv is owned by the session configuration.
func TestShellCommandArgsDoNotAlias(t *testing.T) {
	rest := []string{"file.txt"}
	_, args := shellCommand("vim", rest, config.Shell{})
	args[0] = "mutated"
	if rest[0] != "file.txt" {
		t.Fatalf("returned argv aliases the caller's slice: %v", rest)
	}
}

func TestWindowFailure(t *testing.T) {
	if windowFailure(nil, true) || windowFailure(nil, false) {
		t.Fatal("a clean exit must not fail the process")
	}
	exitErr := exec.Command("/bin/sh", "-c", "exit 1").Run()
	var wantExit *exec.ExitError
	if !errors.As(exitErr, &wantExit) {
		t.Fatalf("setup: expected an *exec.ExitError, got %v", exitErr)
	}
	if !windowFailure(exitErr, true) {
		t.Fatal("-e exit status was ignored")
	}
	if windowFailure(exitErr, false) {
		t.Fatal("an interactive shell's exit status failed the process")
	}
	if !windowFailure(errors.New("startup"), false) {
		t.Fatal("a startup error was ignored")
	}
}

func TestMergedEnv(t *testing.T) {
	t.Setenv("TERM_TEST_BASE", "base")
	env := mergedEnv(map[string]string{"TERM_TEST_BASE": "override", "TERM_TEST_EXTRA": "x"})
	got := map[string]string{}
	for _, entry := range env {
		for i := 0; i < len(entry); i++ {
			if entry[i] == '=' {
				got[entry[:i]] = entry[i+1:]
				break
			}
		}
	}
	if got["TERM_TEST_BASE"] != "override" || got["TERM_TEST_EXTRA"] != "x" {
		t.Fatalf("merged env = %v", got)
	}
}

func TestCursorStyle(t *testing.T) {
	cases := map[string]vt.CursorStyle{
		"block":     vt.CursorBlock,
		"bar":       vt.CursorBar,
		"underline": vt.CursorUnderline,
		"":          vt.CursorBlock,
	}
	for name, want := range cases {
		if got := cursorStyle(name); got != want {
			t.Errorf("cursorStyle(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestConfigDir(t *testing.T) {
	if got := configDir("/tmp/x/config.toml"); got != "/tmp/x" {
		t.Fatalf("configDir = %q", got)
	}
	if got := configDir(""); got == "" {
		t.Fatal("default configDir is empty")
	}
}

func TestResolveFontDefaultsToEmbedded(t *testing.T) {
	face, err := resolveFont(config.Default(), "")
	if err != nil {
		t.Fatalf("resolveFont(default): %v", err)
	}
	if face.Data != nil || face.Index != 0 {
		t.Fatalf("default face = %+v, want the embedded font", face)
	}
}
