package platform

// KeyChord is one printable modified chord delivered by the macOS event
// monitor. AppKit names keys by the active layout and does not deliver
// Control+printable or Command+Option chords through Gio; the monitor forwards
// the physical US base key and modifiers so Ctrl+D, local bindings and the
// terminal encoders behave the same on every input source.
type KeyChord struct {
	// Name is the lowercase ASCII base key (for example "d").
	Name string
	// Super, Alt, Ctrl and Shift are the modifier keys held with the chord.
	Super bool
	Alt   bool
	Ctrl  bool
	Shift bool
	// Down distinguishes a key press (including auto-repeat) from a release.
	Down bool
}
