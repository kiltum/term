package platform

// CommandKey is one Command+Option printable chord delivered by the macOS
// event monitor. AppKit does not turn these chords into a text edit or a
// command selector, so Gio's key path drops them; the monitor forwards the
// base key and modifiers to the UI's normal keybinding lookup instead.
type CommandKey struct {
	// Name is the lowercase ASCII key name (for example "r").
	Name string
	// Super, Alt, Ctrl and Shift are the modifier keys held with the chord.
	Super bool
	Alt   bool
	Ctrl  bool
	Shift bool
}
