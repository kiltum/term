// Package keybind parses and matches keyboard shortcuts for the terminal UI.
//
// A key specification is a "+"-separated list of modifiers followed by one
// key, for example "cmd+shift+pageup" or "ctrl+alt+x". Modifier names and key
// names are case-insensitive; modifiers may appear in any order. Parsing
// produces canonical key tokens, so "PageUp", "pgup" and "pg-up" all become
// "page-up" and "CMD+Shift+G" becomes key "g" with ModSuper and ModShift.
//
// The package is pure: no OS access, no clocks and no goroutines. ParseKey and
// ParseTable return descriptive errors naming the offending specification and
// never panic.
package keybind

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// Mods is a bit set of modifier keys.
type Mods uint8

// Modifier bits.
const (
	ModShift Mods = 1 << iota
	ModAlt
	ModCtrl
	ModSuper
)

// Action names a UI command that a binding can trigger.
type Action string

// Actions understood by the UI.
const (
	ActionNone           Action = "none"
	ActionCopy           Action = "copy"
	ActionPaste          Action = "paste"
	ActionSearch         Action = "search"
	ActionSearchNext     Action = "search-next"
	ActionSearchPrev     Action = "search-prev"
	ActionClearSearch    Action = "clear-search"
	ActionNewWindow      Action = "new-window"
	ActionCloseWindow    Action = "close-window"
	ActionNewTab         Action = "new-tab"
	ActionCloseTab       Action = "close-tab"
	ActionNextTab        Action = "next-tab"
	ActionPrevTab        Action = "prev-tab"
	ActionSelectTab1     Action = "select-tab-1"
	ActionSelectTab2     Action = "select-tab-2"
	ActionSelectTab3     Action = "select-tab-3"
	ActionSelectTab4     Action = "select-tab-4"
	ActionSelectTab5     Action = "select-tab-5"
	ActionSelectTab6     Action = "select-tab-6"
	ActionSelectTab7     Action = "select-tab-7"
	ActionSelectTab8     Action = "select-tab-8"
	ActionSelectTab9     Action = "select-tab-9"
	ActionSplitRight     Action = "split-right"
	ActionSplitDown      Action = "split-down"
	ActionBroadcastInput Action = "broadcast-input"
	ActionClosePane      Action = "close-pane"
	ActionNextPane       Action = "next-pane"
	ActionPrevPane       Action = "prev-pane"
	ActionFocusLeft      Action = "focus-left"
	ActionFocusRight     Action = "focus-right"
	ActionFocusUp        Action = "focus-up"
	ActionFocusDown      Action = "focus-down"
	ActionQuit           Action = "quit"
	ActionScrollUp       Action = "scroll-up"
	ActionScrollDown     Action = "scroll-down"
	ActionScrollPageUp   Action = "scroll-page-up"
	ActionScrollPageDown Action = "scroll-page-down"
	ActionScrollTop      Action = "scroll-top"
	ActionScrollBottom   Action = "scroll-bottom"
	ActionFontIncrease   Action = "font-increase"
	ActionFontDecrease   Action = "font-decrease"
	ActionFontReset      Action = "font-reset"
	ActionReload         Action = "reload-config"
	ActionThemeMenu      Action = "theme-menu"
)

// Binding maps one key and modifier combination to an action.
type Binding struct {
	// Key is the canonical key token, for example "c", "page-up", "f5" or "+".
	Key string
	// Mods is the exact set of modifiers that must be down.
	Mods Mods
	// Action is the command triggered by the binding.
	Action Action
}

// actionByName maps canonical action names to their Action value.
var actionByName = map[string]Action{
	string(ActionNone):           ActionNone,
	string(ActionCopy):           ActionCopy,
	string(ActionPaste):          ActionPaste,
	string(ActionSearch):         ActionSearch,
	string(ActionSearchNext):     ActionSearchNext,
	string(ActionSearchPrev):     ActionSearchPrev,
	string(ActionClearSearch):    ActionClearSearch,
	string(ActionNewWindow):      ActionNewWindow,
	string(ActionCloseWindow):    ActionCloseWindow,
	string(ActionNewTab):         ActionNewTab,
	string(ActionCloseTab):       ActionCloseTab,
	string(ActionNextTab):        ActionNextTab,
	string(ActionPrevTab):        ActionPrevTab,
	string(ActionSelectTab1):     ActionSelectTab1,
	string(ActionSelectTab2):     ActionSelectTab2,
	string(ActionSelectTab3):     ActionSelectTab3,
	string(ActionSelectTab4):     ActionSelectTab4,
	string(ActionSelectTab5):     ActionSelectTab5,
	string(ActionSelectTab6):     ActionSelectTab6,
	string(ActionSelectTab7):     ActionSelectTab7,
	string(ActionSelectTab8):     ActionSelectTab8,
	string(ActionSelectTab9):     ActionSelectTab9,
	string(ActionSplitRight):     ActionSplitRight,
	string(ActionSplitDown):      ActionSplitDown,
	string(ActionBroadcastInput): ActionBroadcastInput,
	string(ActionClosePane):      ActionClosePane,
	string(ActionNextPane):       ActionNextPane,
	string(ActionPrevPane):       ActionPrevPane,
	string(ActionFocusLeft):      ActionFocusLeft,
	string(ActionFocusRight):     ActionFocusRight,
	string(ActionFocusUp):        ActionFocusUp,
	string(ActionFocusDown):      ActionFocusDown,
	string(ActionQuit):           ActionQuit,
	string(ActionScrollUp):       ActionScrollUp,
	string(ActionScrollDown):     ActionScrollDown,
	string(ActionScrollPageUp):   ActionScrollPageUp,
	string(ActionScrollPageDown): ActionScrollPageDown,
	string(ActionScrollTop):      ActionScrollTop,
	string(ActionScrollBottom):   ActionScrollBottom,
	string(ActionFontIncrease):   ActionFontIncrease,
	string(ActionFontDecrease):   ActionFontDecrease,
	string(ActionFontReset):      ActionFontReset,
	string(ActionReload):         ActionReload,
	string(ActionThemeMenu):      ActionThemeMenu,
}

// actionNames holds every valid action name in sorted order.
var actionNames = func() []string {
	names := make([]string, 0, len(actionByName))
	for name := range actionByName {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}()

// Actions returns the sorted list of valid action names, including "none".
// The returned slice is a fresh copy.
func Actions() []string {
	return append([]string(nil), actionNames...)
}

// ParseAction validates an action name and returns its canonical form.
// Matching is case-insensitive and underscores are treated as hyphens, so
// "Scroll_Page_Up" and "scroll-page-up" are the same action.
func ParseAction(s string) (Action, error) {
	name := normalizeAction(s)
	if name == "" {
		return "", fmt.Errorf("keybind: empty action name")
	}
	a, ok := actionByName[name]
	if !ok {
		return "", fmt.Errorf("keybind: unknown action %q", s)
	}
	return a, nil
}

// normalizeAction lowercases an action name and converts underscores to
// hyphens.
func normalizeAction(s string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), "_", "-")
}

// ParseKey parses a key specification such as "cmd+shift+pageup" into a
// canonical key token and its modifier set.
func ParseKey(spec string) (key string, mods Mods, err error) {
	display := spec
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return "", 0, fmt.Errorf("keybind: empty key spec")
	}
	// "+" is a key, not a separator. A trailing "++" is the usual way to
	// write a modifier plus the plus key ("ctrl++"), so rewrite it to the
	// unambiguous "plus" token before splitting.
	if spec == "+" {
		return "+", 0, nil
	}
	if strings.HasSuffix(spec, "++") {
		spec = strings.TrimSuffix(spec, "++") + "+plus"
	}

	for _, raw := range strings.Split(spec, "+") {
		tok := strings.TrimSpace(raw)
		if tok == "" {
			return "", 0, fmt.Errorf("keybind: invalid key spec %q: empty token", display)
		}
		if m, ok := parseModifier(tok); ok {
			if mods&m != 0 {
				return "", 0, fmt.Errorf("keybind: invalid key spec %q: duplicate modifier %q", display, strings.ToLower(tok))
			}
			mods |= m
			continue
		}
		k, ok := canonicalKey(tok)
		if !ok {
			return "", 0, fmt.Errorf("keybind: invalid key spec %q: unknown key %q", display, tok)
		}
		if key != "" {
			return "", 0, fmt.Errorf("keybind: invalid key spec %q: multiple keys %q and %q", display, key, k)
		}
		key = k
	}

	if key == "" {
		return "", 0, fmt.Errorf("keybind: invalid key spec %q: missing key", display)
	}
	return key, mods, nil
}

// parseModifier resolves one modifier token. Matching is case-insensitive and
// every alias maps to the same bit.
func parseModifier(tok string) (Mods, bool) {
	switch strings.ToLower(tok) {
	case "cmd", "command", "super", "meta":
		return ModSuper, true
	case "ctrl", "control":
		return ModCtrl, true
	case "alt", "option", "opt":
		return ModAlt, true
	case "shift":
		return ModShift, true
	}
	return 0, false
}

// canonicalKey resolves one key token to its canonical form.
func canonicalKey(tok string) (string, bool) {
	lower := strings.ToLower(tok)
	switch lower {
	case "return", "enter":
		return "enter", true
	case "esc", "escape":
		return "escape", true
	case "tab":
		return "tab", true
	case "space":
		return "space", true
	case "backspace":
		return "backspace", true
	case "delete", "del":
		return "delete", true
	case "home":
		return "home", true
	case "end":
		return "end", true
	case "pageup", "pg-up", "pgup", "page-up":
		return "page-up", true
	case "pagedown", "pg-down", "pgdn", "page-down":
		return "page-down", true
	case "up", "up-arrow":
		return "up", true
	case "down":
		return "down", true
	case "left":
		return "left", true
	case "right":
		return "right", true
	case "plus":
		return "+", true
	case "minus":
		return "-", true
	case "equal":
		return "=", true
	}

	// A single rune is a literal key. Letters canonicalize to lowercase;
	// digits and punctuation are already stable.
	if r := []rune(tok); len(r) == 1 {
		return string(unicode.ToLower(r[0])), true
	}

	// Function keys f1 through f12. The Gio UI only reports these; higher
	// function keys would parse but could never match a binding.
	if len(lower) > 1 && lower[0] == 'f' {
		digits := lower[1:]
		if isDecimal(digits) {
			if n, err := strconv.Atoi(digits); err == nil && n >= 1 && n <= 12 {
				return lower, true
			}
		}
	}
	return "", false
}

// isDecimal reports whether s is a non-empty run of ASCII digits without a
// leading zero (unless it is exactly "0").
func isDecimal(s string) bool {
	if s == "" {
		return false
	}
	if len(s) > 1 && s[0] == '0' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// ParseTable converts a map of key specifications to action names into
// bindings. Every key and action is validated. The result is sorted by the
// canonical key plus modifier set, and two entries that resolve to the same
// canonical combination are rejected.
func ParseTable(entries map[string]string) ([]Binding, error) {
	if len(entries) == 0 {
		return nil, nil
	}

	// Sort the input specs so errors are deterministic despite map iteration.
	specs := make([]string, 0, len(entries))
	for spec := range entries {
		specs = append(specs, spec)
	}
	sort.Strings(specs)

	bindings := make([]Binding, 0, len(entries))
	seen := make(map[string]string, len(entries))
	for _, spec := range specs {
		key, mods, err := ParseKey(spec)
		if err != nil {
			return nil, err
		}

		actionName := normalizeAction(entries[spec])
		if actionName == "" {
			return nil, fmt.Errorf("keybind: binding %q: empty action name", spec)
		}
		action, ok := actionByName[actionName]
		if !ok {
			return nil, fmt.Errorf("keybind: binding %q: unknown action %q", spec, entries[spec])
		}

		canon := canonicalSpec(key, mods)
		if prev, ok := seen[canon]; ok {
			return nil, fmt.Errorf("keybind: duplicate binding for %q: %q and %q", canon, prev, spec)
		}
		seen[canon] = spec

		bindings = append(bindings, Binding{Key: key, Mods: mods, Action: action})
	}

	sort.Slice(bindings, func(i, j int) bool {
		return canonicalSpec(bindings[i].Key, bindings[i].Mods) <
			canonicalSpec(bindings[j].Key, bindings[j].Mods)
	})
	return bindings, nil
}

// canonicalSpec renders a binding key in a stable order for sorting and
// duplicate detection.
func canonicalSpec(key string, mods Mods) string {
	var b strings.Builder
	if mods&ModSuper != 0 {
		b.WriteString("super+")
	}
	if mods&ModCtrl != 0 {
		b.WriteString("ctrl+")
	}
	if mods&ModAlt != 0 {
		b.WriteString("alt+")
	}
	if mods&ModShift != 0 {
		b.WriteString("shift+")
	}
	b.WriteString(key)
	return b.String()
}

// Defaults returns the built-in UI keybindings as a fresh map from key
// specification to action name.
func Defaults() map[string]string {
	return map[string]string{
		"cmd+q":           "quit",
		"cmd+n":           "new-window",
		"cmd+t":           "new-tab",
		"cmd+shift+w":     "close-tab",
		"cmd+alt+w":       "close-window",
		"cmd+shift+right": "next-tab",
		"cmd+shift+left":  "prev-tab",
		"cmd+1":           "select-tab-1",
		"cmd+2":           "select-tab-2",
		"cmd+3":           "select-tab-3",
		"cmd+4":           "select-tab-4",
		"cmd+5":           "select-tab-5",
		"cmd+6":           "select-tab-6",
		"cmd+7":           "select-tab-7",
		"cmd+8":           "select-tab-8",
		"cmd+9":           "select-tab-9",
		"cmd+d":           "split-right",
		"cmd+shift+d":     "split-down",
		"cmd+shift+i":     "broadcast-input",
		"cmd+w":           "close-pane",
		"cmd+]":           "next-pane",
		"cmd+[":           "prev-pane",
		"cmd+alt+left":    "focus-left",
		"cmd+alt+right":   "focus-right",
		"cmd+alt+up":      "focus-up",
		"cmd+alt+down":    "focus-down",
		"cmd+c":           "copy",
		"cmd+v":           "paste",
		"cmd+f":           "search",
		"cmd+g":           "search-next",
		"cmd+shift+g":     "search-prev",
		"shift+pageup":    "scroll-page-up",
		"shift+pagedown":  "scroll-page-down",
		"shift+home":      "scroll-top",
		"shift+end":       "scroll-bottom",
		"cmd+plus":        "font-increase",
		"cmd+equal":       "font-increase",
		"cmd+shift+plus":  "font-increase",
		"cmd+shift+equal": "font-increase",
		"cmd+minus":       "font-decrease",
		"cmd+0":           "font-reset",
		"cmd+alt+r":       "reload-config",
		"cmd+i":           "theme-menu",
	}
}

// Lookup finds the action bound to an exact canonical key and modifier set.
// Modifiers are not optional: a binding for "g" with ModSuper does not match
// ModSuper|ModShift, and shifted letter names must already be lowercase with
// ModShift set. It returns false when no binding matches; an explicit
// "none" binding is reported as found.
func Lookup(bindings []Binding, key string, mods Mods) (Action, bool) {
	for _, b := range bindings {
		if b.Key == key && b.Mods == mods {
			return b.Action, true
		}
	}
	return ActionNone, false
}
