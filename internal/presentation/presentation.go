// Package presentation holds the UI client's resolved presentation settings.
// It is the client half of the configuration split: fonts, theme, chrome,
// keybindings and policy. The core never receives these values.
package presentation

import (
	"image"

	"gioui.org/unit"

	"github.com/kiltum/term/internal/keybind"
	"github.com/kiltum/term/internal/render"
	"github.com/kiltum/term/vt"
)

// Options is the presentation configuration of one UI process. Every window
// the process opens shares it.
type Options struct {
	Title    string
	FontSize unit.Sp
	Width    unit.Dp
	Height   unit.Dp

	// FontData selects a custom font; nil uses the embedded Go Mono.
	FontData  []byte
	FontIndex int
	// FontBold/FontItalic/FontBoldItalic select style faces. Empty data uses
	// the primary face for that style.
	FontBold       render.StyleFont
	FontItalic     render.StyleFont
	FontBoldItalic render.StyleFont
	// LineHeight multiplies the font's natural line height (0 or 1 = natural).
	LineHeight float64
	// Ligatures enables OpenType shaping for printable ASCII runs.
	Ligatures bool
	// AllowOSCFont allows OSC 50 to change a pane's font.
	AllowOSCFont bool
	// ResolveFont resolves an installed family to font data and a face index.
	// Nil disables OSC 50 font changes.
	ResolveFont func(family string) ([]byte, int, error)
	// FallbackFonts are parsed fallback faces used for glyphs the primary font
	// lacks, in order.
	FallbackFonts []render.FallbackFont
	// ColorGlyph renders emoji clusters. Nil uses the platform default.
	ColorGlyph func(text string, width, height int) (image.Image, bool)
	// EmojiFont selects a specific color emoji family. Empty uses the system
	// emoji font.
	EmojiFont string
	// AppIcon is PNG data for the running application's Dock icon. Nil leaves
	// the platform default.
	AppIcon []byte

	// ClipboardOSC52 is "ask" (default), "allow" or "deny".
	ClipboardOSC52 string
	// NotificationsEnabled controls OSC 9/777 desktop notifications.
	NotificationsEnabled bool
	// BellSound enables the system alert for BEL.
	BellSound bool
	// BellVisual flashes the window for BEL. Both may be enabled; neither
	// means BEL is muted.
	BellVisual bool
	// PasteWarn asks before sending multiline or control-character paste.
	PasteWarn bool
	// PasteMaxBytes bounds one clipboard paste; zero uses 1 MiB.
	PasteMaxBytes int
	// SelectionColor overrides the selection highlight color. The zero value
	// uses the renderer's default accent.
	SelectionColor vt.Color
	// CursorStyle and CursorBlink are the client's DECSCUSR/Mode-12 defaults.
	// Application overrides arrive as session state.
	CursorStyle vt.CursorStyle
	CursorBlink bool
	// Palette is the client theme's 256-color base. A zero palette uses the
	// built-in xterm palette.
	Palette vt.Palette
	// CursorColor is the client's default cursor color.
	CursorColor vt.Color
	// CursorLayoutColors maps a macOS input-source id to the cursor color
	// used while that layout is active. Empty on other platforms.
	CursorLayoutColors map[string]vt.Color
	// ScrollMultiplier is the number of lines per wheel notch when the
	// application is not using mouse reporting. Zero uses 3.
	ScrollMultiplier float64
	// CopyOnSelect copies a completed mouse selection automatically.
	CopyOnSelect bool
	// ClearOnCopy clears the selection after Cmd+C.
	ClearOnCopy bool
	// SelectionWordChars lists extra runes treated as part of a word.
	SelectionWordChars string
	// SessionLabel prefixes notifications and confirmations.
	SessionLabel string
	// Keybindings are the effective window-local shortcuts. Nil uses defaults.
	Keybindings []keybind.Binding
	// SearchCase is the find bar's initial case mode: "sensitive" starts with
	// case matching on; "insensitive" and the legacy "smart" start case off.
	SearchCase string
	// NewWindow opens another terminal window in this process. The client
	// fills it in; Nil makes the action a no-op.
	NewWindow func(dir string)

	// BackgroundColor and ForegroundColor theme the tab bar and pane gaps. The
	// zero value uses a neutral dark chrome.
	BackgroundColor vt.Color
	ForegroundColor vt.Color
	// TabBar overrides tab strip typography and colors.
	TabBar TabBarOptions
	// Padding insets the terminal panes in device-independent points.
	Padding unit.Dp
	// BroadcastBorderColor is the frame color while broadcast input is on.
	// Zero uses red.
	BroadcastBorderColor vt.Color
	// BroadcastBorderWidth is the frame width in dp while broadcast input is
	// on. Zero hides the frame.
	BroadcastBorderWidth unit.Dp
	// AttachNewWindow makes `term attach` run inside a pane open a new window
	// instead of replacing the current one. It is the inverse of the config's
	// attach-in-place option.
	AttachNewWindow bool
	// KeepRunning keeps the app process alive after the last window closes.
	// It is the inverse of the config's quit-on-last-close option.
	KeepRunning bool
	// Opacity sets the macOS window opacity, 0.1 to 1. Zero means opaque.
	Opacity float32
	// Background is an optional image painted behind all panes. Nil uses the
	// theme background.
	Background *Background
}

// TabBarOptions configures the tab strip. It is independent of the terminal
// font settings so tab labels can use a different face.
type TabBarOptions struct {
	// FontData is the parsed font file for tab labels; nil uses Go Mono.
	FontData  []byte
	FontIndex int
	// FontSize is the label size in sp; zero derives it from the bar height.
	FontSize unit.Sp
	// WidthMode is "fit" (default) or "fill".
	WidthMode string
	// MaxWidth caps one tab in dp; zero uses the mode's default.
	MaxWidth unit.Dp
	// DelimiterSize is the vertical tab border width in dp; zero hides it.
	DelimiterSize unit.Dp
	// Colors override the tab strip; the zero value follows the theme.
	Foreground       vt.Color
	Background       vt.Color
	ActiveBackground vt.Color
	Accent           vt.Color
	Delimiter        vt.Color
}

// Background is a decoded window background image.
type Background struct {
	Src     image.Image
	Fit     string
	Opacity float32
	ID      uint64
}

// CursorColorFor returns the configured cursor color for an input-source id.
// A zero color is treated as unset.
func (o Options) CursorColorFor(id string) (vt.Color, bool) {
	c, ok := o.CursorLayoutColors[id]
	if !ok || c == (vt.Color{}) {
		return vt.Color{}, false
	}
	return c, true
}
