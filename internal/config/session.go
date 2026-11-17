package config

// SessionSettings is the part of the configuration consumed by the core and
// passed to pane workers. It deliberately contains no fonts, theme colors,
// opacity, padding, background images, keybindings or client policy: those
// belong to each UI client and never cross the core boundary.
type SessionSettings struct {
	// Shell selects the program started in new panes.
	Shell Shell
	// Env adds environment variables. The returned map is a copy.
	Env map[string]string
	// Scrollback is the retained line capacity.
	Scrollback int
}

// SessionSettings returns a copy of the core/worker-owned settings.
func (c Config) SessionSettings() SessionSettings {
	env := make(map[string]string, len(c.Env))
	for k, v := range c.Env {
		env[k] = v
	}
	return SessionSettings{
		Shell:      c.Shell,
		Env:        env,
		Scrollback: c.Scrollback,
	}
}
