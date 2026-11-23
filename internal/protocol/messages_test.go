package protocol

import (
	"errors"
	"reflect"
	"testing"

	"github.com/kiltum/term/vt"
)

func sampleTopology() TopologyNode {
	return TopologyNode{
		NodeID:    1,
		Direction: SplitRight,
		Ratio:     5000,
		Children: []TopologyNode{
			{NodeID: 2, PaneID: 10},
			{
				NodeID:    3,
				Direction: SplitDown,
				Ratio:     3000,
				Children: []TopologyNode{
					{NodeID: 4, PaneID: 11},
					{NodeID: 5, PaneID: 12},
				},
			},
		},
	}
}

func sampleTabs() []TabTopology {
	return []TabTopology{
		{TabID: 100, Root: sampleTopology(), ActivePane: 11},
		{TabID: 200, Root: TopologyNode{NodeID: 20, PaneID: 20}, ActivePane: 20},
	}
}

func sampleBaseline() QueryBaseline {
	baseline := QueryBaseline{
		Foreground:  RGB{R: 200, G: 200, B: 200},
		Background:  RGB{R: 10, G: 10, B: 10},
		Cursor:      RGB{R: 255, G: 255, B: 255},
		CursorStyle: 1,
		CursorBlink: true,
	}
	baseline.Palette[1] = RGB{R: 1, G: 2, B: 3}
	return baseline
}

func TestMessageRoundTrip(t *testing.T) {
	cases := []Message{
		&ListSessions{},
		&CreateSession{Name: "work", Grid: GridSize{Cols: 120, Rows: 40}, CellPx: CellSize{W: 9, H: 18}},
		&CreateSessionEx{
			Name: "agent", Grid: GridSize{Cols: 100, Rows: 30}, CellPx: CellSize{W: 8, H: 16},
			Config: WorkerSessionConfig{
				Name: "/bin/sh", Args: []string{"-c", "printf hi"},
				Env: []string{"TERM=xterm-256color"}, Dir: "/tmp", Scrollback: 1000,
			},
		},
		&Attach{SessionID: 1, Mode: AttachController, Grid: GridSize{Cols: 80, Rows: 24}, CellPx: CellSize{W: 8, H: 16}, QueryBaseline: &QueryBaseline{}},
		&Attach{SessionID: 2, Mode: AttachObserver, Grid: GridSize{Cols: 80, Rows: 24}, CellPx: CellSize{W: 8, H: 16}},
		&Attach{SessionID: 3, Mode: AttachInput, Grid: GridSize{Cols: 80, Rows: 24}, CellPx: CellSize{W: 8, H: 16}},
		&Attach{SessionID: 4, Mode: AttachInteractive, Grid: GridSize{Cols: 80, Rows: 24}, CellPx: CellSize{W: 8, H: 16}},
		&Detach{},
		&CreateTab{SessionID: 1},
		&SplitPane{PaneID: 10, Direction: SplitDown},
		&ClosePane{PaneID: 10},
		&CloseTab{TabID: 2},
		&SetRatio{NodeID: 3, Ratio: 6000},
		&SetActivePane{PaneID: 11},
		&SetActiveTab{TabID: 100},
		&SetController{ClientID: 99},
		&SetPaneSize{PaneID: 10, Cols: 100, Rows: 30, CellPx: CellSize{W: 10, H: 20}},
		&PaneInput{PaneID: 10, Data: []byte{0x1b, '[', 'A'}},
		&PaneInput{PaneID: 10},
		&PaneFocus{PaneID: 10, Focused: true},
		&SetQueryBaseline{Baseline: sampleBaseline()},
		&PaneScrollRequest{PaneID: 10, FirstDocRow: 1234, MaxRows: 64},
		&PolicyReply{RequestID: 7, Allowed: true, Data: []byte("allow")},
		&PolicyReply{RequestID: 8, Allowed: false},
		&Shutdown{Mode: ShutdownAll},
		&SessionList{Sessions: []SessionSummary{
			{ID: 1, Name: "default", Tabs: 2, Panes: 3, Controllers: 1},
			{ID: 2, Name: "work"},
		}},
		&SessionList{},
		&ListSessionMeta{Cols: 40, Rows: 10},
		&ListSessionProgram{},
		&ListSessionMeta{},
		&SessionMetaList{Sessions: []SessionMeta{
			{
				Summary: SessionSummary{ID: 1, Name: "work", Tabs: 1, Panes: 1}, ActivePane: 10,
				Title: "vim ~/src", CWD: "/home/me/src", Preview: ptr(sampleSessionPreview()),
			},
			{Summary: SessionSummary{ID: 2, Name: "term"}, ActivePane: 11},
		}},
		&SessionMetaList{},
		&RenameSession{SessionID: 3, Name: "auth-refactor"},
		&DeleteSession{SessionID: 3},
		&SessionRenamed{SessionID: 3, Name: "auth-refactor"},
		&SessionProgramList{Sessions: []SessionProgram{
			{
				SessionID: 1, HasState: true, State: vt.ProgramBlocked, Kind: "permission",
				App: "deploy", Title: "EU West", Msg: "Approve deploy?",
				Idle: 1, Working: 2, Done: 1, Blocked: 1,
			},
			{SessionID: 2},
		}},
		&SessionProgramList{},
		&PaneProgram{PaneID: 12, Seq: 9, Records: []ProgramStatus{
			{ID: "build", State: vt.ProgramBlocked, Kind: "permission", Msg: "Approve?"},
		}},
		&PaneProgram{PaneID: 12, Seq: 10},
		&Attached{SessionID: 1, Tabs: sampleTabs(), ActiveTab: 200, PaneIDs: []PaneID{10, 11, 12, 20}},
		&Attached{SessionID: 2},
		&Topology{SessionID: 1, Tabs: sampleTabs(), ActiveTab: 100},
		&Topology{SessionID: 1},
		&PaneFull{PaneID: 12, Snapshot: sampleSnapshot()},
		&PaneDamageUpdate{PaneID: 12, Damage: sampleDamage()},
		&PaneDamageUpdate{PaneID: 12, Damage: PaneDamage{
			Generation: 3, State: samplePaneState(2, 3),
		}},
		&PaneRows{PaneID: 12, RequestID: 7, History: sampleHistory()},
		&PaneRows{PaneID: 12},
		&PaneStateUpdate{PaneID: 12, Generation: 4, State: samplePaneState(80, 24)},
		&PaneHistoryReply{PaneID: 12, RequestID: 7, History: sampleHistory()},
		&Event{PaneID: 12, Event: PaneEvent{Kind: EventTitle, Text: "title"}},
		&Event{PaneID: 12, Event: PaneEvent{Kind: EventClipboard, RequestID: 9, Selection: "c", Data: "aGVsbG8="}},
		&PolicyRequest{RequestID: 9, Event: PaneEvent{Kind: EventClipboard, RequestID: 9, Selection: "c", Data: "aGVsbG8="}},
		&PolicyRequest{RequestID: 10, Event: PaneEvent{Kind: EventNotification, Title: "term", Body: "done"}},
		&PaneChanged{PaneID: 10, State: PaneRunning},
		&PaneChanged{PaneID: 11, State: PaneCrashed, ExitCode: -1},
		&SessionClosed{SessionID: 1, Reason: "last pane exited"},
		&Error{Code: CodeUnsupportedFeature, Message: "file-transfer was not negotiated", RequestID: 7, Retryable: true},
	}

	for _, want := range cases {
		t.Run(want.Type().String(), func(t *testing.T) {
			payload, err := want.Encode()
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			got, err := DecodeMessage(want.Type(), payload)
			if err != nil {
				t.Fatalf("DecodeMessage: %v", err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("decoded = %+v, want %+v", got, want)
			}
		})
	}
}

func TestDecodeMessageDeferredTypes(t *testing.T) {
	deferred := []MessageType{TypeMovePane}
	for _, messageType := range deferred {
		if _, err := DecodeMessage(messageType, nil); !errors.Is(err, ErrUnsupportedPayload) {
			t.Fatalf("%s: error = %v, want ErrUnsupportedPayload", messageType, err)
		}
	}
}

func TestDecodeMessageUnknownType(t *testing.T) {
	for _, messageType := range []MessageType{MessageInvalid, MessageType(0xEE)} {
		if _, err := DecodeMessage(messageType, nil); !errors.Is(err, ErrUnknownMessage) {
			t.Fatalf("type %d: error = %v, want ErrUnknownMessage", messageType, err)
		}
	}
}

func TestDecodeMessageTrailingBytes(t *testing.T) {
	payload, err := (&PaneFocus{PaneID: 1}).Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if _, err := DecodeMessage(TypePaneFocus, append(payload, 0)); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", err)
	}
	if _, err := DecodeMessage(TypeDetach, []byte{0}); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("empty message with payload: error = %v, want ErrInvalidPayload", err)
	}
}

func TestDecodeMessageInvalidBoolean(t *testing.T) {
	payload, err := (&PaneFocus{PaneID: 1, Focused: true}).Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	payload[len(payload)-1] = 2
	if _, err := DecodeMessage(TypePaneFocus, payload); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", err)
	}
}

func TestDecodePaneChangedInvalidState(t *testing.T) {
	payload, err := (&PaneChanged{PaneID: 1, State: PaneRunning}).Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	payload[8] = 3 // pane id is a u64, then the state byte
	if _, err := DecodeMessage(TypePaneChanged, payload); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", err)
	}
}

func TestDecodeSplitPaneInvalidDirection(t *testing.T) {
	payload, err := (&SplitPane{PaneID: 1, Direction: SplitRight}).Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	payload[8] = 2
	if _, err := DecodeMessage(TypeSplitPane, payload); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", err)
	}
}

func TestDecodeAttachInvalidMode(t *testing.T) {
	payload, err := (&Attach{SessionID: 1, Mode: AttachController}).Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	payload[8] = 9 // session id is a u64, then the mode byte
	if _, err := DecodeMessage(TypeAttach, payload); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", err)
	}
}

func TestDecodeGridBounds(t *testing.T) {
	cases := []struct {
		name string
		msg  Message
	}{
		{"create cols", &CreateSession{Name: "x", Grid: GridSize{Cols: MaxGridCols + 1, Rows: 24}}},
		{"create rows", &CreateSession{Name: "x", Grid: GridSize{Cols: 80, Rows: MaxGridRows + 1}}},
		{"create ex cols", &CreateSessionEx{Name: "x", Grid: GridSize{Cols: MaxGridCols + 1, Rows: 24}}},
		{"attach rows", &Attach{SessionID: 1, Mode: AttachController, Grid: GridSize{Cols: 80, Rows: MaxGridRows + 1}}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			payload, err := test.msg.Encode()
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			if _, err := DecodeMessage(test.msg.Type(), payload); !errors.Is(err, ErrInvalidPayload) {
				t.Fatalf("error = %v, want ErrInvalidPayload", err)
			}
		})
	}
}

func TestTopologyEncodeValidation(t *testing.T) {
	tests := []struct {
		name string
		root TopologyNode
	}{
		{
			name: "leaf with children",
			root: TopologyNode{PaneID: 1, Children: []TopologyNode{{PaneID: 2}, {PaneID: 3}}},
		},
		{
			name: "split without id",
			root: TopologyNode{Children: []TopologyNode{{PaneID: 1}, {PaneID: 2}}},
		},
		{
			name: "split with one child",
			root: TopologyNode{NodeID: 1, Children: []TopologyNode{{PaneID: 1}}},
		},
		{
			name: "invalid direction",
			root: TopologyNode{NodeID: 1, Direction: SplitDirection(2), Children: []TopologyNode{{PaneID: 1}, {PaneID: 2}}},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := (&Topology{Tabs: []TabTopology{{TabID: 1, Root: test.root}}}).Encode(); !errors.Is(err, ErrInvalidPayload) {
				t.Fatalf("error = %v, want ErrInvalidPayload", err)
			}
		})
	}
}

func TestTopologyDepthLimit(t *testing.T) {
	node := TopologyNode{NodeID: 1, PaneID: 1}
	for i := 0; i < MaxTopologyDepth+2; i++ {
		node = TopologyNode{
			NodeID:    NodeID(1000 + i),
			Direction: SplitRight,
			Ratio:     5000,
			Children: []TopologyNode{
				node,
				{NodeID: NodeID(2000 + i), PaneID: PaneID(10 + i)},
			},
		}
	}
	if _, err := (&Topology{Tabs: []TabTopology{{TabID: 1, Root: node}}}).Encode(); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", err)
	}
}

func TestTopologyNodeCountLimit(t *testing.T) {
	enc := &encBuf{}
	enc.u64(1) // session id
	enc.u16(1) // tab count
	enc.u64(1) // tab id
	enc.u8(topologySplit)
	enc.u64(1)
	enc.u8(uint8(SplitRight))
	enc.u16(5000)
	enc.u16(MaxTopologyNodes + 1)
	if _, err := DecodeTopology(enc.b); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", err)
	}
}

func TestTopologyZeroPane(t *testing.T) {
	enc := &encBuf{}
	enc.u64(1) // session id
	enc.u16(1) // tab count
	enc.u64(1) // tab id
	enc.u8(topologyLeaf)
	enc.u64(1)
	enc.u64(0)
	if _, err := DecodeTopology(enc.b); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", err)
	}
}

func TestTopologyZeroNodeID(t *testing.T) {
	enc := &encBuf{}
	enc.u64(1) // session id
	enc.u16(1) // tab count
	enc.u64(1) // tab id
	enc.u8(topologySplit)
	enc.u64(0)
	enc.u8(uint8(SplitRight))
	enc.u16(5000)
	enc.u16(2)
	if _, err := DecodeTopology(enc.b); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", err)
	}
}

func TestSessionListCountLimit(t *testing.T) {
	enc := &encBuf{}
	enc.u16(MaxSessions + 1)
	if _, err := DecodeSessionList(enc.b); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", err)
	}
}

func TestSessionClosedInvalidUTF8(t *testing.T) {
	payload, err := (&SessionClosed{SessionID: 1, Reason: "bye"}).Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	payload[len(payload)-1] = 0xff
	if _, err := DecodeMessage(TypeSessionClosed, payload); !errors.Is(err, ErrInvalidUTF8) {
		t.Fatalf("error = %v, want ErrInvalidUTF8", err)
	}
}

func TestPaneInputDataIsCopied(t *testing.T) {
	data := []byte{1, 2, 3}
	payload, err := (&PaneInput{PaneID: 1, Data: data}).Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	got, err := DecodePaneInput(payload)
	if err != nil {
		t.Fatalf("DecodePaneInput: %v", err)
	}
	data[0] = 9
	if got.Data[0] != 1 {
		t.Fatal("decoded data aliases the encoder input")
	}
}

func TestErrorCodeString(t *testing.T) {
	if got := CodeUnsupportedFeature.String(); got != "unsupported_feature" {
		t.Fatalf("String = %q", got)
	}
	if got := ErrorCode(999).String(); got != "ErrorCode(999)" {
		t.Fatalf("String = %q", got)
	}
}

func TestErrorMessage(t *testing.T) {
	err := &Error{Code: CodeNotFound, Message: "no such pane"}
	if got := err.Error(); got != "protocol: not_found: no such pane" {
		t.Fatalf("Error = %q", got)
	}
}

func TestAttachedManyTabs(t *testing.T) {
	tabs := make([]TabTopology, MaxTabs)
	panes := make([]PaneID, MaxTabs)
	for i := range tabs {
		pane := PaneID(i + 1)
		tabs[i] = TabTopology{
			TabID:      TabID(i + 1),
			Root:       TopologyNode{PaneID: pane},
			ActivePane: pane,
		}
		panes[i] = pane
	}
	want := &Attached{SessionID: 1, Tabs: tabs, ActiveTab: MaxTabs, PaneIDs: panes}
	payload, err := want.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	got, err := DecodeMessage(TypeAttached, payload)
	if err != nil {
		t.Fatalf("DecodeMessage: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("decoded %d tabs, want %d", len(got.(*Attached).Tabs), len(want.Tabs))
	}
}

func TestAttachedTabLimit(t *testing.T) {
	tabs := make([]TabTopology, MaxTabs+1)
	for i := range tabs {
		pane := PaneID(i + 1)
		tabs[i] = TabTopology{TabID: TabID(i + 1), Root: TopologyNode{PaneID: pane}, ActivePane: pane}
	}
	if _, err := (&Attached{SessionID: 1, Tabs: tabs}).Encode(); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", err)
	}
	if _, err := (&Topology{SessionID: 1, Tabs: tabs}).Encode(); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("topology error = %v, want ErrInvalidPayload", err)
	}
}

func TestTopologyTabDecodeLimits(t *testing.T) {
	t.Run("count cap", func(t *testing.T) {
		enc := &encBuf{}
		enc.u64(1) // session id
		enc.u16(MaxTabs + 1)
		if _, err := DecodeTopology(enc.b); !errors.Is(err, ErrInvalidPayload) {
			t.Fatalf("error = %v, want ErrInvalidPayload", err)
		}
	})
	t.Run("remaining bytes", func(t *testing.T) {
		enc := &encBuf{}
		enc.u64(1) // session id
		enc.u16(MaxTabs)
		if _, err := DecodeTopology(enc.b); !errors.Is(err, ErrInvalidPayload) {
			t.Fatalf("error = %v, want ErrInvalidPayload", err)
		}
	})
	t.Run("zero active tab allowed", func(t *testing.T) {
		// Two valid leaf tabs share one node budget; a zero active tab means no
		// tab is selected and is allowed for a topology update.
		enc := &encBuf{}
		enc.u64(1)
		enc.u16(2)
		enc.u64(1)
		enc.u8(topologyLeaf)
		enc.u64(1)
		enc.u64(10)
		enc.u64(10)
		enc.u64(2)
		enc.u8(topologyLeaf)
		enc.u64(2)
		enc.u64(11)
		enc.u64(11)
		enc.u64(0) // active tab
		if _, err := DecodeTopology(enc.b); err != nil {
			t.Fatalf("valid two-tab decode: %v", err)
		}
	})
}

func TestTabTopologyValidation(t *testing.T) {
	tests := []struct {
		name      string
		tabs      []TabTopology
		activeTab TabID
	}{
		{
			name: "zero tab id",
			tabs: []TabTopology{{Root: TopologyNode{PaneID: 1}, ActivePane: 1}},
		},
		{
			name: "duplicate tab id",
			tabs: []TabTopology{
				{TabID: 1, Root: TopologyNode{PaneID: 1}, ActivePane: 1},
				{TabID: 1, Root: TopologyNode{PaneID: 2}, ActivePane: 2},
			},
		},
		{
			name:      "active tab missing",
			tabs:      []TabTopology{{TabID: 1, Root: TopologyNode{PaneID: 1}, ActivePane: 1}},
			activeTab: 9,
		},
		{
			name: "active pane outside tree",
			tabs: []TabTopology{{TabID: 1, Root: TopologyNode{PaneID: 1}, ActivePane: 2}},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := (&Topology{Tabs: test.tabs, ActiveTab: test.activeTab}).Encode(); !errors.Is(err, ErrInvalidPayload) {
				t.Fatalf("error = %v, want ErrInvalidPayload", err)
			}
		})
	}

	// A malformed selection decodes as an error too.
	enc := &encBuf{}
	enc.u64(1) // session id
	enc.u16(1) // tab count
	enc.u64(1) // tab id
	enc.u8(topologyLeaf)
	enc.u64(1)
	enc.u64(10)
	enc.u64(10) // active pane
	enc.u64(9)  // active tab not in the list
	if _, err := DecodeTopology(enc.b); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("decode error = %v, want ErrInvalidPayload", err)
	}
}

func TestSetActiveTabValidation(t *testing.T) {
	if _, err := (&SetActiveTab{}).Encode(); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("encode error = %v, want ErrInvalidPayload", err)
	}
	if _, err := DecodeSetActiveTab(make([]byte, 8)); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("decode error = %v, want ErrInvalidPayload", err)
	}
}

func TestClientMessageTrailingBytes(t *testing.T) {
	messages := []Message{
		&ListSessionMeta{Cols: 40, Rows: 10},
		&ListSessionProgram{},
		&PaneProgram{PaneID: 12, Seq: 9, Records: []ProgramStatus{
			{ID: "build", State: vt.ProgramWorking, Msg: "Building"},
		}},
		&RenameSession{SessionID: 1, Name: "work"},
		&SessionMetaList{Sessions: []SessionMeta{{Summary: SessionSummary{ID: 1, Name: "work"}, Title: "vim", CWD: "/tmp"}}},
		&SessionRenamed{SessionID: 1, Name: "work"},
		&PaneFull{PaneID: 12, Snapshot: sampleSnapshot()},
		&PaneDamageUpdate{PaneID: 12, Damage: sampleDamage()},
		&PaneRows{PaneID: 12, RequestID: 7, History: sampleHistory()},
		&PaneStateUpdate{PaneID: 12, Generation: 4, State: samplePaneState(80, 24)},
		&PaneHistoryReply{PaneID: 12, RequestID: 7, History: sampleHistory()},
		&Event{PaneID: 12, Event: PaneEvent{Kind: EventBell}},
		&Event{PaneID: 12, Event: PaneEvent{Kind: EventProgramStatus, Program: &ProgramStatus{
			ID: "us-east", State: vt.ProgramWorking, Progress: 40, App: "deploy",
			Title: "US East", Msg: "Pushing image",
		}}},
		&Event{PaneID: 12, Event: PaneEvent{Kind: EventProgramStatus, Program: &ProgramStatus{Cleared: true}}},
		&Event{PaneID: 12, Event: PaneEvent{Kind: EventImage, Image: &ImagePayload{
			Action: vt.ImagePut, Key: 3, ID: 4, PlacementID: 5,
			Data: []byte("png"), Format: "png", Width: 10, Height: 20,
			Cols: 2, Rows: 1, DocumentRow: 7, Z: -1, FrameGap: -2,
		}}},
		&PolicyRequest{RequestID: 9, Event: PaneEvent{Kind: EventNotification, Title: "t", Body: "b"}},
	}
	for _, message := range messages {
		payload, err := message.Encode()
		if err != nil {
			t.Fatalf("%s Encode: %v", message.Type(), err)
		}
		if _, err := DecodeMessage(message.Type(), append(payload, 0)); !errors.Is(err, ErrInvalidPayload) {
			t.Fatalf("%s: error = %v, want ErrInvalidPayload", message.Type(), err)
		}
	}
}

func TestClientMessageTypeNumbers(t *testing.T) {
	cases := []struct {
		messageType MessageType
		number      uint8
		name        string
	}{
		{TypeSetActiveTab, 22, "SET_ACTIVE_TAB"},
		{TypeCreateSessionEx, 23, "CREATE_SESSION_EX"},
		{TypeListSessionMeta, 24, "LIST_SESSION_META"},
		{TypeRenameSession, 25, "RENAME_SESSION"},
		{TypeListSessionProgram, 26, "LIST_SESSION_PROGRAM"},
		{TypeDeleteSession, 27, "DELETE_SESSION"},
		{TypePaneFull, 34, "PANE_FULL"},
		{TypePaneDamage, 35, "PANE_DAMAGE"},
		{TypePaneRows, 36, "PANE_ROWS"},
		{TypePaneState, 37, "PANE_STATE"},
		{TypePaneHistory, 38, "PANE_HISTORY"},
		{TypeEvent, 39, "EVENT"},
		{TypePolicyRequest, 40, "POLICY_REQUEST"},
		{TypeSessionMetaList, 43, "SESSION_META_LIST"},
		{TypeSessionRenamed, 44, "SESSION_RENAMED"},
		{TypeSessionProgramList, 45, "SESSION_PROGRAM_LIST"},
		{TypePaneProgram, 46, "PANE_PROGRAM"},
	}
	for _, test := range cases {
		if uint8(test.messageType) != test.number {
			t.Fatalf("%s = %d, want %d", test.name, uint8(test.messageType), test.number)
		}
		if got := test.messageType.String(); got != test.name {
			t.Fatalf("String = %q, want %q", got, test.name)
		}
		if !test.messageType.Valid() {
			t.Fatalf("%s is not registered", test.name)
		}
	}
}

func TestBoundedRejectsOversizeFrame(t *testing.T) {
	enc := &encBuf{b: make([]byte, MaxFrame)}
	if _, err := enc.bounded(); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("error = %v, want ErrFrameTooLarge", err)
	}
}

func TestPolicyRequestValidation(t *testing.T) {
	if _, err := (&PolicyRequest{Event: PaneEvent{Kind: EventNotification}}).Encode(); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("zero request id error = %v, want ErrInvalidPayload", err)
	}
	if _, err := (&PolicyRequest{RequestID: 1, Event: PaneEvent{Kind: EventTitle, Text: "x"}}).Encode(); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("non-policy kind error = %v, want ErrInvalidPayload", err)
	}

	// The outer request id and the embedded clipboard request id must agree.
	enc := &encBuf{}
	enc.u64(1) // outer request id
	enc.u8(uint8(EventClipboard))
	enc.u64(2) // mismatching embedded request id
	_ = enc.str("c")
	_ = enc.str("aGVsbG8=")
	enc.boolean(false)
	if _, err := DecodePolicyRequest(enc.b); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("mismatch error = %v, want ErrInvalidPayload", err)
	}
}

func FuzzDecodeMessage(f *testing.F) {
	f.Add([]byte(nil))
	f.Add([]byte{0})
	f.Add([]byte{0xff, 0xfe, 0xfd})
	messageTypes := []MessageType{
		TypeHello,
		TypeHelloOK,
		TypeListSessions,
		TypeCreateSession,
		TypeAttach,
		TypeDetach,
		TypeCreateTab,
		TypeSplitPane,
		TypeClosePane,
		TypeCloseTab,
		TypeSetRatio,
		TypeSetActivePane,
		TypeSetActiveTab,
		TypeCreateSessionEx,
		TypeListSessionMeta,
		TypeRenameSession,
		TypeListSessionProgram,
		TypeDeleteSession,
		TypeSetController,
		TypeSetPaneSize,
		TypePaneInput,
		TypePaneFocus,
		TypeSetQueryBaseline,
		TypePaneScrollRequest,
		TypePolicyReply,
		TypeShutdown,
		TypeSessionList,
		TypeAttached,
		TypeTopology,
		TypePaneChanged,
		TypePaneFull,
		TypePaneDamage,
		TypePaneRows,
		TypePaneState,
		TypePaneHistory,
		TypeEvent,
		TypePolicyRequest,
		TypeSessionClosed,
		TypeError,
		TypeSessionMetaList,
		TypeSessionRenamed,
		TypeSessionProgramList,
		TypePaneProgram,
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, messageType := range messageTypes {
			msg, err := DecodeMessage(messageType, data)
			if err == nil && msg == nil {
				t.Fatalf("%s decoded to a nil message without an error", messageType)
			}
		}
	})
}

func FuzzDecodeClientMessage(f *testing.F) {
	seeds := []Message{
		&PaneFull{PaneID: 12, Snapshot: sampleSnapshot()},
		&PaneDamageUpdate{PaneID: 12, Damage: sampleDamage()},
		&PaneRows{PaneID: 12, RequestID: 7, History: sampleHistory()},
		&PaneStateUpdate{PaneID: 12, Generation: 4, State: samplePaneState(80, 24)},
		&PaneHistoryReply{PaneID: 12, RequestID: 7, History: sampleHistory()},
		&Event{PaneID: 12, Event: PaneEvent{Kind: EventClipboard, RequestID: 9, Selection: "c", Data: "aGVsbG8="}},
		&PolicyRequest{RequestID: 9, Event: PaneEvent{Kind: EventClipboard, RequestID: 9, Selection: "c", Data: "aGVsbG8="}},
	}
	for _, seed := range seeds {
		payload, err := seed.Encode()
		if err == nil {
			f.Add(payload)
		}
	}
	f.Add([]byte(nil))
	f.Add([]byte{0xff, 0xfe, 0xfd})

	messageTypes := []MessageType{
		TypePaneFull,
		TypePaneDamage,
		TypePaneRows,
		TypePaneState,
		TypePaneHistory,
		TypeEvent,
		TypePolicyRequest,
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, messageType := range messageTypes {
			msg, err := DecodeMessage(messageType, data)
			if err == nil && msg == nil {
				t.Fatalf("%s decoded to a nil message without an error", messageType)
			}
		}
	})
}

func TestAttachModeCapabilities(t *testing.T) {
	tests := []struct {
		mode   AttachMode
		input  bool
		resize bool
	}{
		{AttachController, true, true},
		{AttachObserver, false, false},
		{AttachInput, true, false},
		{AttachInteractive, true, true},
		{AttachTransfer, false, false},
	}
	for _, tt := range tests {
		if !tt.mode.Valid() {
			t.Errorf("mode %d not valid", tt.mode)
		}
		if got := tt.mode.Input(); got != tt.input {
			t.Errorf("mode %d Input() = %t, want %t", tt.mode, got, tt.input)
		}
		if got := tt.mode.Resize(); got != tt.resize {
			t.Errorf("mode %d Resize() = %t, want %t", tt.mode, got, tt.resize)
		}
	}
	if AttachMode(5).Valid() {
		t.Error("mode 5 reported valid")
	}
	if !AttachTransfer.Transfer() {
		t.Error("transfer mode cannot transfer")
	}
}

func TestHandoffMessageRoundTrip(t *testing.T) {
	cases := []Message{
		&Handoff{RetryAfterMS: 250, Reason: "core update"},
		&HandoffRequest{Version: 1},
		&HandoffState{Payload: []byte(`{"version":1}`)},
		&HandoffAck{},
		&HandoffAbort{Reason: "worker too old"},
		&GetSessionConfig{SessionID: 5},
		&SessionConfig{SessionID: 5, Config: WorkerSessionConfig{Name: "/bin/zsh", Scrollback: 5000}},
	}
	for _, want := range cases {
		payload, err := want.Encode()
		if err != nil {
			t.Fatalf("%s Encode: %v", want.Type(), err)
		}
		got, err := DecodeMessage(want.Type(), payload)
		if err != nil {
			t.Fatalf("%s Decode: %v", want.Type(), err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s round trip = %#v, want %#v", want.Type(), got, want)
		}
	}
}
