package keybind

import (
	"reflect"
	"sort"
	"strings"
	"testing"
)

func TestParseKey(t *testing.T) {
	tests := []struct {
		spec string
		key  string
		mods Mods
	}{
		// Literal runes.
		{"a", "a", 0},
		{"A", "a", 0},
		{"Z", "z", 0},
		{"0", "0", 0},
		{"9", "9", 0},
		{"?", "?", 0},
		{"%", "%", 0},
		{"-", "-", 0},
		{"=", "=", 0},
		// The plus key itself, including the conventional "ctrl++" spelling.
		{"+", "+", 0},
		{"plus", "+", 0},
		{"ctrl++", "+", ModCtrl},
		{"cmd+shift++", "+", ModSuper | ModShift},

		// Modifier aliases.
		{"cmd+x", "x", ModSuper},
		{"command+x", "x", ModSuper},
		{"super+x", "x", ModSuper},
		{"meta+x", "x", ModSuper},
		{"ctrl+x", "x", ModCtrl},
		{"control+x", "x", ModCtrl},
		{"alt+x", "x", ModAlt},
		{"option+x", "x", ModAlt},
		{"opt+x", "x", ModAlt},
		{"shift+x", "x", ModShift},

		// Case and order independence, spaces around tokens.
		{"CMD+Shift+PageUp", "page-up", ModSuper | ModShift},
		{"shift + CMD + Page-Up", "page-up", ModSuper | ModShift},
		{"shift+cmd+x", "x", ModSuper | ModShift},
		{"x+shift+cmd", "x", ModSuper | ModShift},
		{"  ctrl + alt + delete  ", "delete", ModCtrl | ModAlt},

		// Named keys and aliases.
		{"return", "enter", 0},
		{"enter", "enter", 0},
		{"esc", "escape", 0},
		{"escape", "escape", 0},
		{"tab", "tab", 0},
		{"space", "space", 0},
		{"cmd+space", "space", ModSuper},
		{"backspace", "backspace", 0},
		{"delete", "delete", 0},
		{"del", "delete", 0},
		{"home", "home", 0},
		{"end", "end", 0},
		{"pageup", "page-up", 0},
		{"pg-up", "page-up", 0},
		{"pgup", "page-up", 0},
		{"page-up", "page-up", 0},
		{"pagedown", "page-down", 0},
		{"pg-down", "page-down", 0},
		{"pgdn", "page-down", 0},
		{"page-down", "page-down", 0},
		{"up", "up", 0},
		{"up-arrow", "up", 0},
		{"down", "down", 0},
		{"left", "left", 0},
		{"right", "right", 0},

		// Punctuation names.
		{"plus", "+", 0},
		{"super+plus", "+", ModSuper},
		{"minus", "-", 0},
		{"equal", "=", 0},
		{"cmd+minus", "-", ModSuper},
		{"cmd+equal", "=", ModSuper},

		// Function keys.
		{"f1", "f1", 0},
		{"F5", "f5", 0},
		{"f12", "f12", 0},
		{"cmd+f12", "f12", ModSuper},
	}
	for _, tt := range tests {
		key, mods, err := ParseKey(tt.spec)
		if err != nil {
			t.Errorf("ParseKey(%q) error: %v", tt.spec, err)
			continue
		}
		if key != tt.key || mods != tt.mods {
			t.Errorf("ParseKey(%q) = (%q, %02b), want (%q, %02b)", tt.spec, key, mods, tt.key, tt.mods)
		}
	}
}

func TestParseKeyErrors(t *testing.T) {
	tests := []struct {
		spec string
		want string
	}{
		{"", "empty key spec"},
		{"   ", "empty key spec"},
		{"+x", "empty token"},
		{"x+", "empty token"},
		{"cmd++x", "empty token"},
		{"cmd+ ", "empty token"},

		{"shift+SHIFT+x", "duplicate modifier"},
		{"cmd+meta+x", "duplicate modifier"},
		{"ctrl+control+x", "duplicate modifier"},
		{"opt+alt+x", "duplicate modifier"},
		{"alt+option+cmd+command+x", "duplicate modifier"},

		{"cmd", "missing key"},
		{"shift", "missing key"},
		{"cmd+shift", "missing key"},
		{"hyper+x", "unknown key"},
		{"foo", "unknown key"},
		{"page up", "unknown key"},
		{"insert", "unknown key"},
		{"ins", "unknown key"},
		{"f0", "unknown key"},
		{"f13", "unknown key"},
		{"f24", "unknown key"},
		{"f25", "unknown key"},
		{"f01", "unknown key"},

		{"x+y", "multiple keys"},
		{"cmd+x+y", "multiple keys"},
		{"x+cmd+y", "multiple keys"},
	}
	for _, tt := range tests {
		key, mods, err := ParseKey(tt.spec)
		if err == nil {
			t.Errorf("ParseKey(%q) = (%q, %02b), want error", tt.spec, key, mods)
			continue
		}
		if !strings.Contains(err.Error(), tt.want) {
			t.Errorf("ParseKey(%q) error = %q, want it to contain %q", tt.spec, err, tt.want)
		}
		if tt.spec != "" && tt.spec != "   " && !strings.Contains(err.Error(), tt.spec) {
			t.Errorf("ParseKey(%q) error = %q, want it to name the spec", tt.spec, err)
		}
	}
}

// TestParseKeyFKeyBounds pins the exact accepted range for function keys.
func TestParseKeyFKeyBounds(t *testing.T) {
	for i := 1; i <= 12; i++ {
		spec := "f" + itoa(i)
		key, _, err := ParseKey(spec)
		if err != nil {
			t.Fatalf("ParseKey(%q) error: %v", spec, err)
		}
		if key != spec {
			t.Errorf("ParseKey(%q) = %q, want %q", spec, key, spec)
		}
	}
	for _, spec := range []string{"f0", "f13", "f24", "f25", "f99", "f1x", "f-1"} {
		if _, _, err := ParseKey(spec); err == nil {
			t.Errorf("ParseKey(%q) succeeded, want error", spec)
		}
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [3]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func TestParseAction(t *testing.T) {
	valid := map[string]Action{
		"none":             ActionNone,
		"copy":             ActionCopy,
		"paste":            ActionPaste,
		"search":           ActionSearch,
		"search-next":      ActionSearchNext,
		"search-prev":      ActionSearchPrev,
		"clear-search":     ActionClearSearch,
		"new-window":       ActionNewWindow,
		"close-window":     ActionCloseWindow,
		"new-tab":          ActionNewTab,
		"close-tab":        ActionCloseTab,
		"next-tab":         ActionNextTab,
		"prev-tab":         ActionPrevTab,
		"select-tab-1":     ActionSelectTab1,
		"select-tab-2":     ActionSelectTab2,
		"select-tab-3":     ActionSelectTab3,
		"select-tab-4":     ActionSelectTab4,
		"select-tab-5":     ActionSelectTab5,
		"select-tab-6":     ActionSelectTab6,
		"select-tab-7":     ActionSelectTab7,
		"select-tab-8":     ActionSelectTab8,
		"select-tab-9":     ActionSelectTab9,
		"split-right":      ActionSplitRight,
		"split-down":       ActionSplitDown,
		"close-pane":       ActionClosePane,
		"next-pane":        ActionNextPane,
		"prev-pane":        ActionPrevPane,
		"focus-left":       ActionFocusLeft,
		"focus-right":      ActionFocusRight,
		"focus-up":         ActionFocusUp,
		"focus-down":       ActionFocusDown,
		"quit":             ActionQuit,
		"scroll-up":        ActionScrollUp,
		"scroll-down":      ActionScrollDown,
		"scroll-page-up":   ActionScrollPageUp,
		"scroll-page-down": ActionScrollPageDown,
		"scroll-top":       ActionScrollTop,
		"scroll-bottom":    ActionScrollBottom,
		"font-increase":    ActionFontIncrease,
		"font-decrease":    ActionFontDecrease,
		"font-reset":       ActionFontReset,
		"reload-config":    ActionReload,
		"theme-menu":       ActionThemeMenu,
		"Theme_Menu":       ActionThemeMenu,
	}
	for name, want := range valid {
		got, err := ParseAction(name)
		if err != nil {
			t.Errorf("ParseAction(%q) error: %v", name, err)
			continue
		}
		if got != want {
			t.Errorf("ParseAction(%q) = %q, want %q", name, got, want)
		}
	}

	// Case-insensitive, underscore-tolerant, space-tolerant.
	aliases := map[string]Action{
		"COPY":             ActionCopy,
		"  Search-Next  ":  ActionSearchNext,
		"Scroll_Page_Up":   ActionScrollPageUp,
		"close_window":     ActionCloseWindow,
		"FONT_RESET":       ActionFontReset,
		"search_prev":      ActionSearchPrev,
		"font_increase":    ActionFontIncrease,
		"Reload_Config":    ActionReload,
		"scroll__page_up?": "",
	}
	for name, want := range aliases {
		got, err := ParseAction(name)
		if want == "" {
			if err == nil {
				t.Errorf("ParseAction(%q) = %q, want error", name, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseAction(%q) error: %v", name, err)
			continue
		}
		if got != want {
			t.Errorf("ParseAction(%q) = %q, want %q", name, got, want)
		}
	}

	for _, name := range []string{"", "   ", "explode", "scroll", "none_", "search_next_"} {
		if got, err := ParseAction(name); err == nil {
			t.Errorf("ParseAction(%q) = %q, want error", name, got)
		}
	}
}

func TestActions(t *testing.T) {
	got := Actions()
	want := []string{
		"broadcast-input",
		"clear-search",
		"close-pane",
		"close-tab",
		"close-window",
		"copy",
		"focus-down",
		"focus-left",
		"focus-right",
		"focus-up",
		"font-decrease",
		"font-increase",
		"font-reset",
		"new-tab",
		"new-window",
		"next-pane",
		"next-tab",
		"none",
		"paste",
		"prev-pane",
		"prev-tab",
		"quit",
		"reload-config",
		"scroll-bottom",
		"scroll-down",
		"scroll-page-down",
		"scroll-page-up",
		"scroll-top",
		"scroll-up",
		"search",
		"search-next",
		"search-prev",
		"select-tab-1",
		"select-tab-2",
		"select-tab-3",
		"select-tab-4",
		"select-tab-5",
		"select-tab-6",
		"select-tab-7",
		"select-tab-8",
		"select-tab-9",
		"split-down",
		"split-right",
		"theme-menu",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Actions() = %v, want %v", got, want)
	}
	if !sort.StringsAreSorted(got) {
		t.Errorf("Actions() is not sorted: %v", got)
	}
	for i := 1; i < len(got); i++ {
		if got[i] == got[i-1] {
			t.Errorf("Actions() contains duplicate %q", got[i])
		}
	}

	// The returned slice must be a fresh copy.
	got[0] = "mutated"
	if again := Actions(); again[0] != "broadcast-input" {
		t.Errorf("Actions() exposes shared state: %q", again[0])
	}
}

func TestParseTable(t *testing.T) {
	entries := map[string]string{
		"shift+pageup":    "scroll-page-up",
		"cmd+q":           "QUIT",
		"cmd+shift+g":     "search_prev",
		"cmd+plus":        "font-increase",
		"ctrl+alt+delete": "none",
	}
	bindings, err := ParseTable(entries)
	if err != nil {
		t.Fatalf("ParseTable error: %v", err)
	}
	if len(bindings) != len(entries) {
		t.Fatalf("len(bindings) = %d, want %d", len(bindings), len(entries))
	}

	// Sorted by canonical spec.
	for i := 1; i < len(bindings); i++ {
		prev := canonicalSpec(bindings[i-1].Key, bindings[i-1].Mods)
		cur := canonicalSpec(bindings[i].Key, bindings[i].Mods)
		if prev >= cur {
			t.Errorf("bindings not sorted: %q before %q", prev, cur)
		}
	}

	want := map[Binding]bool{
		{Key: "page-up", Mods: ModShift, Action: ActionScrollPageUp}:    true,
		{Key: "q", Mods: ModSuper, Action: ActionQuit}:                  true,
		{Key: "g", Mods: ModSuper | ModShift, Action: ActionSearchPrev}: true,
		{Key: "+", Mods: ModSuper, Action: ActionFontIncrease}:          true,
		{Key: "delete", Mods: ModCtrl | ModAlt, Action: ActionNone}:     true,
	}
	for _, b := range bindings {
		if !want[b] {
			t.Errorf("unexpected binding %+v", b)
		}
	}

	// Same input produces the same output despite map iteration.
	again, err := ParseTable(entries)
	if err != nil {
		t.Fatalf("ParseTable second call error: %v", err)
	}
	if !reflect.DeepEqual(bindings, again) {
		t.Errorf("ParseTable is not deterministic:\n%v\n%v", bindings, again)
	}
}

func TestParseTableEmpty(t *testing.T) {
	for _, entries := range []map[string]string{nil, {}} {
		bindings, err := ParseTable(entries)
		if err != nil {
			t.Errorf("ParseTable(%v) error: %v", entries, err)
		}
		if len(bindings) != 0 {
			t.Errorf("ParseTable(%v) = %v, want empty", entries, bindings)
		}
	}
}

func TestParseTableDuplicates(t *testing.T) {
	tests := []struct {
		name    string
		entries map[string]string
	}{
		{
			name: "modifier order",
			entries: map[string]string{
				"cmd+shift+g": "search-prev",
				"shift+cmd+g": "search-next",
			},
		},
		{
			name: "case",
			entries: map[string]string{
				"Cmd+G": "search-next",
				"cmd+g": "search-prev",
			},
		},
		{
			name: "modifier aliases",
			entries: map[string]string{
				"super+x": "copy",
				"cmd+x":   "paste",
			},
		},
		{
			name: "key aliases",
			entries: map[string]string{
				"pageup":  "scroll-page-up",
				"page-up": "scroll-page-down",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bindings, err := ParseTable(tt.entries)
			if err == nil {
				t.Fatalf("ParseTable(%v) = %v, want duplicate error", tt.entries, bindings)
			}
			if !strings.Contains(err.Error(), "duplicate binding") {
				t.Errorf("error = %q, want duplicate binding", err)
			}
			for spec := range tt.entries {
				if !strings.Contains(err.Error(), spec) {
					t.Errorf("error = %q, want it to name %q", err, spec)
				}
			}
		})
	}
}

func TestParseTableValidation(t *testing.T) {
	tests := []struct {
		name    string
		entries map[string]string
		want    string
	}{
		{"unknown action", map[string]string{"cmd+q": "explode"}, "unknown action"},
		{"empty action", map[string]string{"cmd+q": ""}, "empty action"},
		{"invalid key", map[string]string{"hyper+q": "copy"}, "unknown key"},
		{"invalid spec", map[string]string{"cmd+": "copy"}, "empty token"},
		{"duplicate modifier", map[string]string{"cmd+meta+q": "copy"}, "duplicate modifier"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bindings, err := ParseTable(tt.entries)
			if err == nil {
				t.Fatalf("ParseTable(%v) = %v, want error", tt.entries, bindings)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want it to contain %q", err, tt.want)
			}
			for spec := range tt.entries {
				if !strings.Contains(err.Error(), spec) {
					t.Errorf("error = %q, want it to name spec %q", err, spec)
				}
			}
		})
	}
}

func TestDefaults(t *testing.T) {
	want := map[string]string{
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
	got := Defaults()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Defaults() = %v, want %v", got, want)
	}

	// Every default must parse, and the table must be duplicate-free.
	bindings, err := ParseTable(got)
	if err != nil {
		t.Fatalf("ParseTable(Defaults()) error: %v", err)
	}
	if len(bindings) != len(want) {
		t.Fatalf("len(bindings) = %d, want %d", len(bindings), len(want))
	}

	// Defaults returns a fresh map on every call.
	got["cmd+q"] = "copy"
	if again := Defaults(); again["cmd+q"] != "quit" {
		t.Errorf("Defaults() exposes shared state: cmd+q = %q", again["cmd+q"])
	}
}

func TestDefaultsLookup(t *testing.T) {
	bindings, err := ParseTable(Defaults())
	if err != nil {
		t.Fatalf("ParseTable(Defaults()) error: %v", err)
	}
	tests := []struct {
		key  string
		mods Mods
		want Action
	}{
		{"q", ModSuper, ActionQuit},
		{"w", ModSuper, ActionClosePane},
		{"t", ModSuper, ActionNewTab},
		{"w", ModSuper | ModShift, ActionCloseTab},
		{"d", ModSuper, ActionSplitRight},
		{"d", ModSuper | ModShift, ActionSplitDown},
		{"right", ModSuper | ModShift, ActionNextTab},
		{"left", ModSuper | ModShift, ActionPrevTab},
		{"1", ModSuper, ActionSelectTab1},
		{"2", ModSuper, ActionSelectTab2},
		{"9", ModSuper, ActionSelectTab9},
		{"]", ModSuper, ActionNextPane},
		{"[", ModSuper, ActionPrevPane},
		{"left", ModSuper | ModAlt, ActionFocusLeft},
		{"right", ModSuper | ModAlt, ActionFocusRight},
		{"up", ModSuper | ModAlt, ActionFocusUp},
		{"down", ModSuper | ModAlt, ActionFocusDown},
		{"c", ModSuper, ActionCopy},
		{"v", ModSuper, ActionPaste},
		{"f", ModSuper, ActionSearch},
		{"g", ModSuper, ActionSearchNext},
		{"g", ModSuper | ModShift, ActionSearchPrev},
		{"page-up", ModShift, ActionScrollPageUp},
		{"page-down", ModShift, ActionScrollPageDown},
		{"home", ModShift, ActionScrollTop},
		{"end", ModShift, ActionScrollBottom},
		{"+", ModSuper, ActionFontIncrease},
		{"-", ModSuper, ActionFontDecrease},
		{"0", ModSuper, ActionFontReset},
		{"r", ModSuper | ModAlt, ActionReload},
	}
	for _, tt := range tests {
		got, ok := Lookup(bindings, tt.key, tt.mods)
		if !ok {
			t.Errorf("Lookup(%q, %02b) not found, want %q", tt.key, tt.mods, tt.want)
			continue
		}
		if got != tt.want {
			t.Errorf("Lookup(%q, %02b) = %q, want %q", tt.key, tt.mods, got, tt.want)
		}
	}
}

func TestLookup(t *testing.T) {
	bindings := []Binding{
		{Key: "x", Mods: ModCtrl, Action: ActionCopy},
		{Key: "x", Mods: ModCtrl | ModShift, Action: ActionPaste},
		{Key: "q", Mods: ModSuper, Action: ActionNone},
		{Key: "page-up", Mods: ModAlt, Action: ActionScrollPageUp},
	}

	tests := []struct {
		key  string
		mods Mods
		want Action
		ok   bool
	}{
		{"x", ModCtrl, ActionCopy, true},
		{"x", ModCtrl | ModShift, ActionPaste, true},
		{"q", ModSuper, ActionNone, true}, // explicit unbind is still a found binding
		{"page-up", ModAlt, ActionScrollPageUp, true},

		// Exact modifiers only, no implicit shift/alt.
		{"x", 0, ActionNone, false},
		{"x", ModShift, ActionNone, false},
		{"x", ModCtrl | ModAlt, ActionNone, false},
		{"q", 0, ActionNone, false},
		{"q", ModSuper | ModShift, ActionNone, false},
		{"page-up", 0, ActionNone, false},

		// Canonical key required.
		{"X", ModCtrl, ActionNone, false},
		{"pageup", ModAlt, ActionNone, false},
		{"+", ModSuper, ActionNone, false},
	}
	for _, tt := range tests {
		got, ok := Lookup(bindings, tt.key, tt.mods)
		if ok != tt.ok || got != tt.want {
			t.Errorf("Lookup(%q, %02b) = (%q, %v), want (%q, %v)", tt.key, tt.mods, got, ok, tt.want, tt.ok)
		}
	}
}

func TestLookupNil(t *testing.T) {
	if got, ok := Lookup(nil, "x", 0); ok || got != ActionNone {
		t.Errorf("Lookup(nil, ...) = (%q, %v), want (%q, false)", got, ok, ActionNone)
	}
}
