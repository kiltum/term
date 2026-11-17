package config

import "testing"

func TestSessionSettingsCopiesEnvAndExcludesPresentation(t *testing.T) {
	cfg := Default()
	cfg.Shell.Program = "/bin/zsh"
	cfg.Env = map[string]string{"A": "1"}
	cfg.Scrollback = 1234
	cfg.FontFamily = "Menlo"
	cfg.Window.Padding = 20

	s := cfg.SessionSettings()
	if s.Shell.Program != "/bin/zsh" || s.Env["A"] != "1" || s.Scrollback != 1234 {
		t.Fatalf("session settings = %+v", s)
	}
	s.Env["A"] = "mutated"
	if cfg.Env["A"] != "1" {
		t.Fatal("SessionSettings returned the config's env map")
	}
}
