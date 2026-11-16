package platform

// Frame is a window frame in native screen points. It is deliberately a plain
// value: the UI, state file and platform backend exchange it without importing
// AppKit types.
type Frame struct {
	X      int
	Y      int
	Width  int
	Height int
}

// Valid reports whether the frame has usable dimensions.
func (f Frame) Valid() bool { return f.Width > 0 && f.Height > 0 }
