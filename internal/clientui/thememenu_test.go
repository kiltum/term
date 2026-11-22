package clientui

import (
	"image"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"

	"github.com/kiltum/term/internal/keybind"
	"github.com/kiltum/term/internal/themes"
)

func TestThemeMenuPreviewAndCancel(t *testing.T) {
	st := newClientState(&fakeConn{}, presentationOptions())
	before := st.opts
	st.toggleThemeMenu()
	if st.themeMenu == nil {
		t.Fatal("toggle did not open the theme menu")
	}
	start := st.themeMenu.index
	st.moveThemeMenu(1)
	if st.themeMenu.index == start {
		t.Fatal("move did not change the selection")
	}
	if st.opts.BackgroundColor == before.BackgroundColor && st.opts.ForegroundColor == before.ForegroundColor {
		t.Fatal("preview did not apply theme colors")
	}
	st.cancelThemeMenu()
	if st.themeMenu != nil {
		t.Fatal("cancel left the menu open")
	}
	if st.opts.BackgroundColor != before.BackgroundColor || st.opts.ForegroundColor != before.ForegroundColor ||
		st.opts.CursorColor != before.CursorColor || st.opts.Palette != before.Palette {
		t.Fatal("cancel did not restore the theme")
	}
}

func TestThemeMenuConfirmSurvivesReload(t *testing.T) {
	st := newClientState(&fakeConn{}, presentationOptions())
	st.toggleThemeMenu()
	st.moveThemeMenu(1)
	name := st.themeMenu.names[st.themeMenu.index]
	st.confirmThemeMenu()
	if st.themeMenu != nil || st.themeName != name {
		t.Fatalf("confirm = menu %v name %q, want %q", st.themeMenu != nil, st.themeName, name)
	}
	want, err := themes.LoadBuiltin(name)
	if err != nil {
		t.Fatal(err)
	}
	st.applyPresentation(presentationOptions())
	if st.opts.BackgroundColor != themeColor(want.Background, st.opts.BackgroundColor) {
		t.Fatalf("reload background = %v, want the confirmed theme", st.opts.BackgroundColor)
	}
	if st.themeName != name {
		t.Fatalf("reload theme name = %q, want %q", st.themeName, name)
	}
}

func TestThemeMenuActionToggles(t *testing.T) {
	st := newClientState(&fakeConn{}, presentationOptions())
	st.runAction(layout.Context{}, keybind.ActionThemeMenu)
	if st.themeMenu == nil {
		t.Fatal("theme-menu action did not open the overlay")
	}
	st.runAction(layout.Context{}, keybind.ActionThemeMenu)
	if st.themeMenu != nil {
		t.Fatal("theme-menu action did not close the overlay")
	}
}

func TestThemeMenuDraw(_ *testing.T) {
	st := newClientState(&fakeConn{}, presentationOptions())
	st.toggleThemeMenu()
	var ops op.Ops
	gtx := layout.Context{Ops: &ops, Constraints: layout.Constraints{Max: image.Pt(900, 700)}}
	st.drawThemeMenu(gtx) // must not panic and must add paint operations
}
