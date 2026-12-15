package corecmd

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kiltum/term/internal/config"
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

func TestShellCommandArgsDoNotAlias(t *testing.T) {
	rest := []string{"file.txt"}
	_, args := shellCommand("vim", rest, config.Shell{})
	args[0] = "mutated"
	if rest[0] != "file.txt" {
		t.Fatalf("returned argv aliases the caller's slice: %v", rest)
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

func TestChooseWorkingDir(t *testing.T) {
	cases := []struct {
		name       string
		configured string
		cwd        string
		home       string
		bundled    bool
		want       string
	}{
		{"configured wins", "/work", "/tmp", "/Users/u", true, "/work"},
		{"bundle starts home", "", "/", "/Users/u", true, "/Users/u"},
		{"root starts home", "", "/", "/Users/u", false, "/Users/u"},
		{"cli keeps cwd", "", "/tmp", "/Users/u", false, "/tmp"},
		{"empty cwd starts home", "", "", "/Users/u", false, "/Users/u"},
	}
	for _, tc := range cases {
		if got := chooseWorkingDir(tc.configured, tc.cwd, tc.home, tc.bundled); got != tc.want {
			t.Errorf("%s: chooseWorkingDir = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestParseUserShell(t *testing.T) {
	cases := map[string]string{
		"UserShell: /opt/homebrew/bin/bash\n": "/opt/homebrew/bin/bash",
		"UserShell: /bin/zsh":                 "/bin/zsh",
		"not a shell record":                  "",
		"":                                    "",
	}
	for in, want := range cases {
		if got := parseUserShell(in); got != want {
			t.Errorf("parseUserShell(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLocaleFromApple(t *testing.T) {
	cases := map[string]string{
		"en_US@rg=ruzzzz": "en_US.UTF-8",
		"ru-RU":           "ru_RU.UTF-8",
		"en_US":           "en_US.UTF-8",
		"":                "en_US.UTF-8",
		"C":               "en_US.UTF-8",
	}
	for in, want := range cases {
		if got := localeFromApple(in); got != want {
			t.Errorf("localeFromApple(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMergedEnvDropsEmptyLocale(t *testing.T) {
	t.Setenv("LC_CTYPE", "")
	t.Setenv("LC_COLLATE", "")
	t.Setenv("LC_ALL", "")
	t.Setenv("LANG", "")
	got := map[string]string{}
	for _, entry := range mergedEnv(map[string]string{"LC_NUMERIC": ""}) {
		for i := 0; i < len(entry); i++ {
			if entry[i] == '=' {
				got[entry[:i]] = entry[i+1:]
				break
			}
		}
	}
	if got["LANG"] == "" {
		t.Fatalf("merged env has no LANG: %v", got)
	}
	if !strings.HasSuffix(got["LANG"], ".UTF-8") {
		t.Fatalf("LANG = %q, want a UTF-8 locale", got["LANG"])
	}
	for _, key := range []string{"LC_CTYPE", "LC_COLLATE", "LC_ALL", "LC_NUMERIC"} {
		if v, ok := got[key]; ok && v == "" {
			t.Fatalf("%s survived as an empty value", key)
		}
	}
}

func TestStartupWorkingDirInheritance(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	inherited := t.TempDir()
	if got := startupWorkingDir("", inherited); got != inherited {
		t.Fatalf("inherited dir = %q, want %q", got, inherited)
	}
	if got := startupWorkingDir("/configured", inherited); got != "/configured" {
		t.Fatalf("configured dir = %q, want /configured", got)
	}
	if got := startupWorkingDir("", filepath.Join(inherited, "missing")); got != home && got != "/" {
		// In a bundle-style process with no HOME the home fallback is used;
		// otherwise the launch cwd is used. Either way a missing inherited
		// directory must not be returned.
		cwd, _ := os.Getwd()
		if got != cwd {
			t.Fatalf("missing inherited dir = %q, want %q or %q", got, home, cwd)
		}
	}
}

func TestCoreOptionsHonorsThemeOverride(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("[theme]\nfile = \"/missing/theme.toml\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := coreOptions(path, "", "", nil); err == nil {
		t.Fatal("missing theme file was accepted without -theme")
	}
	if _, _, err := coreOptions(path, "default", "", nil); err != nil {
		t.Fatalf("coreOptions with -theme override: %v", err)
	}
}
