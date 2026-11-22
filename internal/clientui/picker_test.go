package clientui

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"gioui.org/io/key"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/opentype"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/vt"
)

func pickerSessions() []protocol.SessionSummary {
	return []protocol.SessionSummary{
		{ID: 1, Name: "one", Controllers: 1},
		{ID: 2, Name: "two"},
		{ID: 3, Name: "three"},
	}
}

func TestFirstPickIndex(t *testing.T) {
	if got := firstPickIndex(pickerSessions()); got != 1 {
		t.Fatalf("first free index = %d, want 1", got)
	}
	allAttached := []protocol.SessionSummary{{ID: 1, Controllers: 1}}
	if got := firstPickIndex(allAttached); got != 1 {
		t.Fatalf("all attached index = %d, want the new-session row", got)
	}
}

func TestPickerNavigationAndAttachedError(t *testing.T) {
	st := newClientState(&fakeConn{}, presentationOptions())
	sessions := pickerSessions()
	st.picker = &pickerState{sessions: sessions, index: 1}
	st.handlePickerKey(key.Event{Name: key.NameDownArrow, State: key.Press})
	if st.picker.index != 2 {
		t.Fatalf("down index = %d, want 2", st.picker.index)
	}
	st.handlePickerKey(key.Event{Name: key.NameDownArrow, State: key.Press})
	if st.picker.index != 3 {
		t.Fatalf("new-session index = %d, want 3", st.picker.index)
	}
	st.handlePickerKey(key.Event{Name: key.NameUpArrow, State: key.Press})
	if st.picker.index != 2 {
		t.Fatalf("up index = %d, want 2", st.picker.index)
	}
	st.picker.index = 0
	st.handlePickerKey(key.Event{Name: key.NameReturn, State: key.Press})
	if st.picker.loading {
		t.Fatal("attached row started an attach")
	}
	if !strings.Contains(st.picker.err, "already attached") {
		t.Fatalf("attached row error = %q", st.picker.err)
	}
}

func TestPickerJumpKeys(t *testing.T) {
	st := newClientState(&fakeConn{}, presentationOptions())
	st.picker = &pickerState{sessions: pickerSessions(), index: 1}
	last := len(st.picker.sessions) // the new-session row
	st.handlePickerKey(key.Event{Name: key.Name("G"), State: key.Press, Modifiers: key.ModShift})
	if st.picker.index != last {
		t.Fatalf("shift+g index = %d, want %d", st.picker.index, last)
	}
	st.handlePickerKey(key.Event{Name: key.Name("g"), State: key.Press})
	if st.picker.index != 0 {
		t.Fatalf("g index = %d, want 0", st.picker.index)
	}
	st.handlePickerKey(key.Event{Name: key.Name("j"), State: key.Press})
	if st.picker.index != 1 {
		t.Fatalf("j index = %d, want 1", st.picker.index)
	}
	st.handlePickerKey(key.Event{Name: key.Name("k"), State: key.Press})
	if st.picker.index != 0 {
		t.Fatalf("k index = %d, want 0", st.picker.index)
	}
}

func TestPickerRowsMatchSessionsAndNew(t *testing.T) {
	p := &pickerState{sessions: pickerSessions(), index: 1}
	size := image.Pt(900, 600)
	rows := pickerRows(size, p, 14)
	if len(rows) != len(p.sessions)+1 {
		t.Fatalf("rows = %d, want %d", len(rows), len(p.sessions)+1)
	}
	for i := 1; i < len(rows); i++ {
		if rows[i].Min.Y < rows[i-1].Max.Y {
			t.Fatalf("rows overlap: %+v %+v", rows[i-1], rows[i])
		}
	}
	img := renderPicker(900, 600, p, tabStyle{
		bg:       color.NRGBA{R: 0x10, G: 0x10, B: 0x10, A: 255},
		fg:       color.NRGBA{R: 0xe0, G: 0xe0, B: 0xe0, A: 255},
		activeBG: color.NRGBA{R: 0x30, G: 0x30, B: 0x30, A: 255},
		accent:   color.NRGBA{R: 0x3b, G: 0x82, B: 0xf6, A: 255},
	}, testPickerFace(t), testPickerFace(t), vt.DefaultPalette())
	if img.Bounds().Dx() != 900 || img.Bounds().Dy() != 600 {
		t.Fatalf("picker image = %v", img.Bounds())
	}
}

func testPickerFace(t *testing.T) font.Face {
	t.Helper()
	f, err := opentype.Parse(gomono.TTF)
	if err != nil {
		t.Fatal(err)
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: 14, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = face.Close() })
	return face
}

func TestPickerLabelsUseNameAndTitle(t *testing.T) {
	cases := []struct {
		name  string
		sum   protocol.SessionSummary
		meta  protocol.SessionMeta
		prim  string
		detai string
	}{
		{
			name: "renamed wins",
			sum:  protocol.SessionSummary{ID: 1, Name: "auth-refactor"},
			meta: protocol.SessionMeta{Title: "claude ✳ auth-refactor", CWD: "/src/api"},
			prim: "auth-refactor", detai: "claude ✳ auth-refactor  ·  /src/api",
		},
		{
			name: "title for default name",
			sum:  protocol.SessionSummary{ID: 2, Name: "term"},
			meta: protocol.SessionMeta{Title: "vim ~/src", CWD: "/home/me/src"},
			prim: "vim ~/src", detai: "/home/me/src",
		},
		{
			name: "fallback to id",
			sum:  protocol.SessionSummary{ID: 3, Name: "term"},
			prim: "session 3",
		},
	}
	for _, tc := range cases {
		prim, detail := pickerLabels(tc.sum, tc.meta)
		if prim != tc.prim || detail != tc.detai {
			t.Errorf("%s: labels = %q / %q, want %q / %q", tc.name, prim, detail, tc.prim, tc.detai)
		}
	}
}

func TestPickerPreviewRendersSampledGrid(t *testing.T) {
	p := &pickerState{
		sessions: []protocol.SessionSummary{{ID: 1, Name: "term"}},
		meta: map[protocol.SessionID]protocol.SessionMeta{
			1: {
				Summary: protocol.SessionSummary{ID: 1, Name: "term"},
				Title:   "vim ~/src",
				CWD:     "/home/me/src",
				Preview: &protocol.SessionPreview{
					PaneID: 10, Cols: 2, Rows: 1,
					Lines: []protocol.CellRow{{
						Index: 0,
						Cells: []vt.Cell{
							{Rune: 'x', Width: 1, FG: vt.RGBColor(255, 255, 255), BG: vt.RGBColor(200, 10, 10)},
							{Rune: 'y', Width: 1},
						},
					}},
				},
			},
		},
		index: 0,
	}
	size := image.Pt(900, 600)
	if !pickerShowsPreview(p, size) {
		t.Fatal("preview panel was not shown for a session with a sample")
	}
	face := testPickerFace(t)
	textH := face.Metrics().Ascent.Ceil() + face.Metrics().Descent.Ceil()
	panel, _ := pickerLayout(size, p, textH)
	list, preview := pickerColumns(panel, true)
	if list.Dx() <= 0 || preview.Dx() <= 0 {
		t.Fatalf("columns = %v / %v", list, preview)
	}
	img := renderPicker(size.X, size.Y, p, tabStyle{
		bg:       color.NRGBA{R: 0x10, G: 0x10, B: 0x10, A: 255},
		fg:       color.NRGBA{R: 0xe0, G: 0xe0, B: 0xe0, A: 255},
		activeBG: color.NRGBA{R: 0x30, G: 0x30, B: 0x30, A: 255},
		accent:   color.NRGBA{R: 0x3b, G: 0x82, B: 0xf6, A: 255},
	}, face, face, vt.DefaultPalette())
	found := false
	for y := preview.Min.Y; y < preview.Max.Y && !found; y++ {
		for x := preview.Min.X; x < preview.Max.X; x++ {
			c := img.RGBAAt(x, y)
			if c.R > 150 && c.G < 60 && c.B < 60 {
				found = true
				break
			}
		}
	}
	if !found {
		t.Fatal("preview cell background was not rendered")
	}
}

func TestPickerProgramStateLabels(t *testing.T) {
	blocked := protocol.SessionProgram{HasState: true, State: vt.ProgramBlocked, Kind: "permission", Msg: "Approve deploy?"}
	if got := pickerProgramState(blocked); got != "blocked · permission" {
		t.Fatalf("row state = %q", got)
	}
	if got := pickerProgramDetail(blocked); !strings.Contains(got, "blocked · permission") || !strings.Contains(got, "Approve deploy?") {
		t.Fatalf("detail = %q", got)
	}
	if got := pickerProgramState(protocol.SessionProgram{}); got != "" {
		t.Fatalf("empty state = %q", got)
	}
}

func TestProgramRecordsDriveTabMarker(t *testing.T) {
	pane := &paneState{}
	pane.applyProgramStatus(&protocol.ProgramStatus{
		State: vt.ProgramWorking, App: "make",
	})
	if got := pane.programState(); got != vt.ProgramWorking {
		t.Fatalf("pane state = %v", got)
	}
	pane.applyProgramStatus(&protocol.ProgramStatus{
		ID: "child", State: vt.ProgramBlocked, Kind: "question",
	})
	if got := pane.programState(); got != vt.ProgramBlocked {
		t.Fatalf("pane state = %v, want blocked", got)
	}
	tab := &tabState{root: &paneNode{pane: pane}}
	if got := tab.programState(); got != vt.ProgramBlocked {
		t.Fatalf("tab state = %v", got)
	}
	if got := programGlyph(tab.programState()); got != "!" {
		t.Fatalf("glyph = %q", got)
	}

	// A child clear leaves the parent record and the working marker.
	pane.applyProgramStatus(&protocol.ProgramStatus{ID: "child", Cleared: true})
	if got := pane.programState(); got != vt.ProgramWorking {
		t.Fatalf("state after child clear = %v", got)
	}
	// A root clear removes everything.
	pane.applyProgramStatus(&protocol.ProgramStatus{Cleared: true})
	if got := pane.programState(); got != vt.ProgramStateUnknown {
		t.Fatalf("state after root clear = %v", got)
	}
}

func TestTabLabelShowsProgramMarker(t *testing.T) {
	pane := &paneState{mirror: client.NewMirror(10, 3)}
	pane.mirror.SetTitle("deploy")
	pane.applyProgramStatus(&protocol.ProgramStatus{State: vt.ProgramBlocked, Kind: "permission"})
	tabs := []*tabState{{root: &paneNode{pane: pane}, active: pane}}
	if got := tabLabels(tabs)[0]; got != "! deploy" {
		t.Fatalf("tab label = %q", got)
	}
	pane.applyProgramStatus(&protocol.ProgramStatus{Cleared: true})
	if got := tabLabels(tabs)[0]; got != "deploy" {
		t.Fatalf("label after clear = %q", got)
	}
}

func TestPickerCancelledRenameKeepsName(t *testing.T) {
	st := newClientState(nil, presentationOptions())
	st.picker = &pickerState{
		sessions: []protocol.SessionSummary{{ID: 1, Name: "build"}},
		renameCh: make(chan pickerRenameResult, 1),
	}
	st.picker.renameBusy = true
	st.picker.renameCh <- pickerRenameResult{sid: 1}
	st.pollPicker()
	if got := st.picker.sessions[0].Name; got != "build" {
		t.Fatalf("cancelled rename changed the name to %q", got)
	}
}

func TestApplyProgramStateUsesSequence(t *testing.T) {
	p := &paneState{}
	p.applyProgramState(&protocol.PaneProgram{PaneID: 1, Seq: 2, Records: []protocol.ProgramStatus{
		{ID: "a", State: vt.ProgramWorking},
	}})
	if got := p.programState(); got != vt.ProgramWorking {
		t.Fatalf("state = %v", got)
	}
	// An older replay must not resurrect a cleared record.
	p.applyProgramState(&protocol.PaneProgram{PaneID: 1, Seq: 1, Records: []protocol.ProgramStatus{
		{ID: "a", State: vt.ProgramBlocked},
	}})
	if got := p.programState(); got != vt.ProgramWorking {
		t.Fatalf("stale state applied: %v", got)
	}
	p.applyProgramState(&protocol.PaneProgram{PaneID: 1, Seq: 3})
	if got := p.programState(); got != vt.ProgramStateUnknown {
		t.Fatalf("newer clear ignored: %v", got)
	}
}

func TestPickerDeleteConfirmation(t *testing.T) {
	st := newClientState(&fakeConn{}, presentationOptions())
	st.picker = &pickerState{sessions: pickerSessions(), index: 1, deleteCh: make(chan pickerDeleteResult, 1)}
	st.handlePickerKey(key.Event{Name: key.Name("d"), State: key.Press})
	if !st.picker.deleteAsk {
		t.Fatal("d did not ask for confirmation")
	}
	st.handlePickerKey(key.Event{Name: key.Name("n"), State: key.Press})
	if st.picker.deleteAsk {
		t.Fatal("n did not cancel")
	}
	// The new-session row is not deletable.
	st.picker.index = len(st.picker.sessions)
	st.handlePickerKey(key.Event{Name: key.Name("d"), State: key.Press})
	if st.picker.deleteAsk {
		t.Fatal("new-session row offered a delete")
	}
}

func TestRemovePickerSession(t *testing.T) {
	st := newClientState(&fakeConn{}, presentationOptions())
	st.picker = &pickerState{
		sessions: pickerSessions(),
		meta:     map[protocol.SessionID]protocol.SessionMeta{1: {Title: "one"}},
		programs: map[protocol.SessionID]protocol.SessionProgram{1: {SessionID: 1}},
		index:    1,
	}
	st.removePickerSession(1)
	if len(st.picker.sessions) != len(pickerSessions())-1 || st.picker.sessions[0].ID == 1 {
		t.Fatalf("sessions after delete = %+v", st.picker.sessions)
	}
	if _, ok := st.picker.meta[1]; ok {
		t.Fatal("deleted session metadata survived")
	}
	if _, ok := st.picker.programs[1]; ok {
		t.Fatal("deleted session program state survived")
	}
	if st.picker.index != 1 {
		t.Fatalf("index = %d, want 1", st.picker.index)
	}
}
