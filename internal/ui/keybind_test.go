package ui

import (
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"

	"github.com/kiltum/term/internal/keybind"
	"github.com/kiltum/term/internal/search"
)

func TestBindingSpec(t *testing.T) {
	tests := []struct {
		name string
		ev   key.Event
		key  string
		mods keybind.Mods
		ok   bool
	}{
		{"letter", key.Event{Name: "C", Modifiers: key.ModCommand}, "c", keybind.ModSuper, true},
		{"shifted letter", key.Event{Name: "G", Modifiers: key.ModCommand | key.ModShift}, "g", keybind.ModSuper | keybind.ModShift, true},
		{"shifted punctuation", key.Event{Name: "=", Modifiers: key.ModCommand | key.ModShift}, "=", keybind.ModSuper | keybind.ModShift, true},
		{"page up", key.Event{Name: key.NamePageUp, Modifiers: key.ModShift}, "page-up", keybind.ModShift, true},
		{"function", key.Event{Name: key.NameF5}, "f5", 0, true},
		{"space", key.Event{Name: key.NameSpace}, "space", 0, true},
		{"bare modifier", key.Event{Name: key.NameCtrl}, "", 0, false},
		{"named but unrepresentable", key.Event{Name: key.NameBack}, "", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			k, mods, ok := bindingSpec(tt.ev)
			if ok != tt.ok || k != tt.key || mods != tt.mods {
				t.Fatalf("bindingSpec = (%q, %v, %v), want (%q, %v, %v)",
					k, mods, ok, tt.key, tt.mods, tt.ok)
			}
		})
	}
}

// TestBindingSpecPlatformShortcut pins the platform shortcut modifier. On
// macOS ModShortcut is Command and must map to Super; on Linux it is Ctrl and
// must stay Ctrl alone (the old code also added Super, making Ctrl chords
// unreachable).
func TestBindingSpecPlatformShortcut(t *testing.T) {
	k, mods, ok := bindingSpec(key.Event{Name: "K", Modifiers: key.ModShortcut})
	if !ok || k != "k" {
		t.Fatalf("bindingSpec = (%q, %v, %v)", k, mods, ok)
	}
	if key.ModShortcut == key.ModCtrl {
		if mods != keybind.ModCtrl {
			t.Fatalf("ModShortcut on this platform is Ctrl but mapped to %v, want ModCtrl", mods)
		}
	} else if mods != keybind.ModSuper {
		t.Fatalf("ModShortcut mapped to %v, want ModSuper", mods)
	}

	// A bare Ctrl chord is Ctrl on every platform.
	_, mods, ok = bindingSpec(key.Event{Name: "K", Modifiers: key.ModCtrl})
	if !ok || mods != keybind.ModCtrl {
		t.Fatalf("bare Ctrl mapped to %v (ok=%v), want ModCtrl", mods, ok)
	}
}

func TestLookupBindingDefaultsAndOverrides(t *testing.T) {
	bindings, err := keybind.ParseTable(keybind.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	a := newTestApp()
	a.bindings = bindings

	if action, ok := a.lookupBinding(key.Event{Name: "C", Modifiers: key.ModCommand}); !ok || action != keybind.ActionCopy {
		t.Fatalf("cmd+c = (%q, %v)", action, ok)
	}
	if action, ok := a.lookupBinding(key.Event{Name: "N", Modifiers: key.ModCommand}); !ok || action != keybind.ActionNewWindow {
		t.Fatalf("cmd+n = (%q, %v)", action, ok)
	}
	if action, ok := a.lookupBinding(key.Event{Name: "W", Modifiers: key.ModCommand}); !ok || action != keybind.ActionClosePane {
		t.Fatalf("cmd+w = (%q, %v)", action, ok)
	}
	if action, ok := a.lookupBinding(key.Event{Name: "T", Modifiers: key.ModCommand}); !ok || action != keybind.ActionNewTab {
		t.Fatalf("cmd+t = (%q, %v)", action, ok)
	}
	if action, ok := a.lookupBinding(key.Event{Name: "D", Modifiers: key.ModCommand}); !ok || action != keybind.ActionSplitRight {
		t.Fatalf("cmd+d = (%q, %v)", action, ok)
	}
	if action, ok := a.lookupBinding(key.Event{Name: "D", Modifiers: key.ModCommand | key.ModShift}); !ok || action != keybind.ActionSplitDown {
		t.Fatalf("cmd+shift+d = (%q, %v)", action, ok)
	}
	if action, ok := a.lookupBinding(key.Event{Name: key.NamePageUp, Modifiers: key.ModShift}); !ok || action != keybind.ActionScrollPageUp {
		t.Fatalf("shift+pageup = (%q, %v)", action, ok)
	}
	if action, ok := a.lookupBinding(key.Event{Name: key.NameLeftArrow, Modifiers: key.ModCommand | key.ModAlt}); !ok || action != keybind.ActionFocusLeft {
		t.Fatalf("cmd+alt+left = (%q, %v)", action, ok)
	}
	if action, ok := a.lookupBinding(key.Event{Name: "W", Modifiers: key.ModCommand | key.ModAlt}); !ok || action != keybind.ActionCloseWindow {
		t.Fatalf("cmd+alt+w = (%q, %v)", action, ok)
	}
	if action, ok := a.lookupBinding(key.Event{Name: "R", Modifiers: key.ModCommand | key.ModAlt}); !ok || action != keybind.ActionReload {
		t.Fatalf("cmd+alt+r = (%q, %v)", action, ok)
	}
	// Exact modifiers: Ctrl+Shift+G is not the search-prev binding.
	if action, ok := a.lookupBinding(key.Event{Name: "G", Modifiers: key.ModCtrl | key.ModShift}); ok {
		t.Fatalf("ctrl+shift+g unexpectedly matched %q", action)
	}

	overrides, err := keybind.ParseTable(map[string]string{
		"ctrl+shift+k": "search",
		"cmd+c":        "none",
	})
	if err != nil {
		t.Fatal(err)
	}
	a.bindings = overrides
	if action, ok := a.lookupBinding(key.Event{Name: "K", Modifiers: key.ModCtrl | key.ModShift}); !ok || action != keybind.ActionSearch {
		t.Fatalf("ctrl+shift+k = (%q, %v)", action, ok)
	}
	if action, ok := a.lookupBinding(key.Event{Name: "C", Modifiers: key.ModCommand}); !ok || action != keybind.ActionNone {
		t.Fatalf("unbound cmd+c = (%q, %v)", action, ok)
	}
}

func TestSearchCase(t *testing.T) {
	for _, tt := range []struct {
		name string
		want search.CaseMode
	}{
		{"", search.SmartCase},
		{"smart", search.SmartCase},
		{"sensitive", search.CaseSensitive},
		{"insensitive", search.CaseInsensitive},
		{"bogus", search.SmartCase},
	} {
		if got := searchCase(tt.name); got != tt.want {
			t.Errorf("searchCase(%q) = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestNewWindowAction(t *testing.T) {
	called := make(chan struct{}, 1)
	a := newTestApp()
	a.opts = Options{NewWindow: func(string) { called <- struct{}{} }}
	a.runAction(layout.Context{}, keybind.ActionNewWindow)
	select {
	case <-called:
	case <-time.After(time.Second):
		t.Fatal("new-window action did not call the opener")
	}
}
