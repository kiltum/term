package protocol

import (
	"bytes"
	"errors"
	"reflect"
	"testing"
	"testing/iotest"

	"github.com/kiltum/term/vt"
)

func sampleWorkerInit() *WorkerInit {
	return &WorkerInit{
		Major: MajorVersion,
		Minor: MinorVersion,
		Features: []Feature{
			{Name: FeatureObserverClient, Version: 1},
			{Name: FeatureAgentStatus, Version: 2},
		},
		Limits: DefaultLimits(),
		PaneID: 12,
		Config: WorkerSessionConfig{
			Name:       "/bin/zsh",
			Args:       []string{"-l", "-c", "echo hi"},
			Env:        []string{"TERM=xterm-256color", "LANG=en_US.UTF-8"},
			Dir:        "/tmp/work",
			Scrollback: 10000,
		},
		Grid:     GridSize{Cols: 120, Rows: 40},
		CellPx:   CellSize{W: 9, H: 18},
		LogLevel: 1,
	}
}

func sampleWorkerEvents() []PaneEvent {
	return []PaneEvent{
		{Kind: EventTitle, Text: "window title"},
		{Kind: EventIconTitle, Text: "icon title"},
		{Kind: EventBell},
		{Kind: EventCWD, Text: "file:///tmp/work"},
		{Kind: EventNotification, Title: "term", Body: "build finished"},
		{Kind: EventClipboard, RequestID: 9, Selection: "c", Data: "aGVsbG8=", Query: false},
		{Kind: EventClipboard, RequestID: 10, Selection: "c", Data: "Pz8=", Query: true},
		{Kind: EventShellIntegration, PromptKind: 'D', ExitCode: 0},
		{Kind: EventShellIntegration, PromptKind: 'B', ExitCode: -1},
		{Kind: EventPointerShape, Text: "pointer"},
		{Kind: EventFont, Text: "Menlo"},
		{Kind: EventAgentStatus, AgentState: AgentWorking, Text: "building"},
		{Kind: EventProgramStatus, Program: &ProgramStatus{
			ID: "build/test", State: vt.ProgramBlocked, Kind: "question",
			App: "build", Title: "Test", Msg: "Retry?",
		}},
		{Kind: EventProgramStatus, Program: &ProgramStatus{ID: "build", Cleared: true}},
	}
}

func sampleHistory() PaneHistory {
	return PaneHistory{
		FirstDocRow: 42,
		Clusters:    map[uint32]string{5: "é"},
		Links:       map[uint32]vt.Hyperlink{5: {URI: "https://example.com"}},
		Rows: []CellRow{
			{Index: 0, Wrapped: true, Cells: []vt.Cell{{Rune: 'a', Width: 1, Cluster: 5}}},
			{Index: 1, Wrapped: false, Cells: []vt.Cell{{Rune: 'b', Width: 1, Link: 5}}},
		},
	}
}

func workerMessages() []Message {
	//nolint:prealloc // fixed test table
	messages := []Message{
		sampleWorkerInit(),
		&WorkerReady{
			PaneID:   12,
			PID:      3456,
			Major:    MajorVersion,
			Minor:    MinorVersion,
			Features: []Feature{{Name: FeatureObserverClient, Version: 1}},
		},
		&WorkerInput{PaneID: 12, Data: []byte{0x1b, '[', 'A'}},
		&WorkerInput{PaneID: 12},
		&WorkerResize{PaneID: 12, Cols: 100, Rows: 30, CellPx: CellSize{W: 10, H: 20}},
		&WorkerSnapshotRequest{PaneID: 12, Generation: 4},
		&WorkerHistoryRequest{PaneID: 12, RequestID: 7, First: 100, Count: 64},
		&WorkerPolicyReply{RequestID: 9, Allowed: true, Data: []byte("allow")},
		&WorkerPolicyReply{RequestID: 10},
		&WorkerSetInterest{PaneID: 12, WantDamage: true},
		&WorkerSetInterest{PaneID: 12},
		&WorkerShutdown{},
		&WorkerFull{PaneID: 12, Snapshot: sampleSnapshot()},
		&WorkerDamage{PaneID: 12, Damage: sampleDamage()},
		&WorkerRows{PaneID: 12, RequestID: 7, History: sampleHistory()},
		&WorkerState{PaneID: 12, Generation: 4, State: samplePaneState(80, 24)},
		&WorkerExit{PaneID: 12, Status: 0, Signal: 0},
		&WorkerExit{PaneID: 12, Status: -1, Signal: 15},
		&WorkerError{Code: CodeInternal, Message: "reader failed", RequestID: 7, Retryable: true},
		&WorkerFatal{Code: CodeInternal, Message: "pty failed"},
		&WorkerPreviewRequest{PaneID: 12, RequestID: 21, Cols: 40, Rows: 10},
		&WorkerPreview{PaneID: 12, RequestID: 21, Preview: sampleSessionPreview()},
		&WorkerProgram{PaneID: 12, Seq: 7, Records: []ProgramStatus{
			{ID: "build", State: vt.ProgramWorking, App: "make", Progress: 40, Msg: "Building"},
		}},
		&WorkerProgram{PaneID: 12, Seq: 8},
		&WorkerQueryBaseline{PaneID: 12, Baseline: QueryBaseline{
			Foreground: RGB{R: 1, G: 2, B: 3}, Background: RGB{R: 4, G: 5, B: 6},
			Cursor: RGB{R: 7, G: 8, B: 9}, CursorStyle: 2, CursorBlink: true,
		}},
		&WorkerQueryBaseline{PaneID: 12},
		&WorkerQuiesce{Generation: 9},
		&WorkerQuiesced{Generation: 9},
		&WorkerAdopt{
			Generation: 9,
			Major:      MajorVersion,
			Minor:      MinorVersion,
			Features:   []Feature{{Name: FeatureObserverClient, Version: 1}},
			Limits:     DefaultLimits(),
		},
		&WorkerAdopted{Generation: 9, PaneID: 12},
		&WorkerResume{Generation: 9},
		&WorkerPing{Sequence: 3},
		&WorkerPong{Sequence: 3},
		&WorkerSetScrollback{PaneID: 12, Scrollback: 5000},
	}
	for _, event := range sampleWorkerEvents() {
		messages = append(messages, &WorkerEvent{PaneID: 12, Event: event})
	}
	return messages
}

func TestWorkerMessageRoundTrip(t *testing.T) {
	for _, want := range workerMessages() {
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

func TestWorkerMessageTypeNumbers(t *testing.T) {
	cases := []struct {
		messageType MessageType
		number      uint8
		name        string
	}{
		{TypeWorkerInit, 64, "WORKER_INIT"},
		{TypeWorkerReady, 65, "WORKER_READY"},
		{TypeWorkerInput, 66, "WORKER_INPUT"},
		{TypeWorkerResize, 67, "WORKER_RESIZE"},
		{TypeWorkerSnapshotRequest, 68, "WORKER_SNAPSHOT_REQUEST"},
		{TypeWorkerHistoryRequest, 69, "WORKER_HISTORY_REQUEST"},
		{TypeWorkerPolicyReply, 70, "WORKER_POLICY_REPLY"},
		{TypeWorkerSetInterest, 71, "WORKER_SET_INTEREST"},
		{TypeWorkerShutdown, 72, "WORKER_SHUTDOWN"},
		{TypeWorkerFull, 73, "WORKER_FULL"},
		{TypeWorkerDamage, 74, "WORKER_DAMAGE"},
		{TypeWorkerRows, 75, "WORKER_ROWS"},
		{TypeWorkerState, 76, "WORKER_STATE"},
		{TypeWorkerEvent, 77, "WORKER_EVENT"},
		{TypeWorkerExit, 78, "WORKER_EXIT"},
		{TypeWorkerError, 79, "WORKER_ERROR"},
		{TypeWorkerFatal, 80, "WORKER_FATAL"},
		{TypeWorkerPreviewRequest, 81, "WORKER_PREVIEW_REQUEST"},
		{TypeWorkerPreview, 82, "WORKER_PREVIEW"},
		{TypeWorkerProgram, 83, "WORKER_PROGRAM"},
		{TypeWorkerQueryBaseline, 84, "WORKER_QUERY_BASELINE"},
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

func TestDecodeMessageUnknownWorkerBlockTypes(t *testing.T) {
	for _, messageType := range []MessageType{MessageType(63), MessageType(93), MessageType(0xEE)} {
		if _, err := DecodeMessage(messageType, nil); !errors.Is(err, ErrUnknownMessage) {
			t.Fatalf("type %d: error = %v, want ErrUnknownMessage", messageType, err)
		}
	}
}

func TestWorkerMessageTrailingBytes(t *testing.T) {
	for _, message := range workerMessages() {
		payload, err := message.Encode()
		if err != nil {
			t.Fatalf("%s Encode: %v", message.Type(), err)
		}
		payload = append(payload, 0)
		if _, err := DecodeMessage(message.Type(), payload); !errors.Is(err, ErrInvalidPayload) {
			t.Fatalf("%s: error = %v, want ErrInvalidPayload", message.Type(), err)
		}
	}
}

func TestWorkerFramesChunkedDecode(t *testing.T) {
	wants := []Message{
		&WorkerFull{PaneID: 12, Snapshot: sampleSnapshot()},
		&WorkerDamage{PaneID: 12, Damage: sampleDamage()},
		&WorkerRows{PaneID: 12, RequestID: 7, History: sampleHistory()},
		&WorkerState{PaneID: 12, Generation: 4, State: samplePaneState(80, 24)},
	}
	for _, want := range wants {
		t.Run(want.Type().String(), func(t *testing.T) {
			var wire bytes.Buffer
			writer := NewWriter(&wire, DefaultLimits())
			if err := writer.WriteMessage(want); err != nil {
				t.Fatalf("WriteMessage: %v", err)
			}
			reader := NewReader(iotest.OneByteReader(bytes.NewReader(wire.Bytes())), DefaultLimits())
			got, err := reader.ReadMessage()
			if err != nil {
				t.Fatalf("ReadMessage: %v", err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("message = %+v, want %+v", got, want)
			}
		})
	}
}

func TestWorkerFramesDecodeTruncated(t *testing.T) {
	messages := []Message{
		&WorkerFull{PaneID: 12, Snapshot: sampleSnapshot()},
		&WorkerDamage{PaneID: 12, Damage: sampleDamage()},
		&WorkerRows{PaneID: 12, RequestID: 7, History: sampleHistory()},
		&WorkerState{PaneID: 12, Generation: 4, State: samplePaneState(80, 24)},
	}
	for _, message := range messages {
		t.Run(message.Type().String(), func(t *testing.T) {
			payload, err := message.Encode()
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			for _, cut := range []int{0, 1, len(payload) / 2, len(payload) - 1} {
				if _, err := DecodeMessage(message.Type(), payload[:cut]); err == nil {
					t.Fatalf("truncated at %d decoded without an error", cut)
				}
			}
		})
	}
}

func TestWorkerHistoryRequestBounds(t *testing.T) {
	for _, count := range []uint32{0, MaxRowsPerMessage + 1} {
		m := &WorkerHistoryRequest{PaneID: 1, RequestID: 1, Count: count}
		if _, err := m.Encode(); !errors.Is(err, ErrInvalidPayload) {
			t.Fatalf("count %d: error = %v, want ErrInvalidPayload", count, err)
		}
	}

	enc := &encBuf{}
	enc.u64(1)
	enc.u64(1)
	enc.u64(0)
	enc.u32(MaxRowsPerMessage + 1)
	if _, err := DecodeWorkerHistoryRequest(enc.b); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("decode error = %v, want ErrInvalidPayload", err)
	}
}

func TestWorkerResizeBounds(t *testing.T) {
	tests := []*WorkerResize{
		{PaneID: 1, Cols: 0, Rows: 24},
		{PaneID: 1, Cols: 80, Rows: 0},
		{PaneID: 1, Cols: MaxGridCols + 1, Rows: 24},
		{PaneID: 1, Cols: 80, Rows: MaxGridRows + 1},
	}
	for _, m := range tests {
		if _, err := m.Encode(); !errors.Is(err, ErrInvalidPayload) {
			t.Fatalf("%+v: error = %v, want ErrInvalidPayload", m, err)
		}
	}
}

func TestWorkerInitBounds(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*WorkerInit)
	}{
		{"args", func(m *WorkerInit) { m.Config.Args = make([]string, MaxArgs+1) }},
		{"env", func(m *WorkerInit) { m.Config.Env = make([]string, MaxEnv+1) }},
		{"scrollback", func(m *WorkerInit) { m.Config.Scrollback = MaxScrollback + 1 }},
		{"grid cols", func(m *WorkerInit) { m.Grid.Cols = 0 }},
		{"grid rows", func(m *WorkerInit) { m.Grid.Rows = MaxGridRows + 1 }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			m := sampleWorkerInit()
			test.mutate(m)
			if _, err := m.Encode(); !errors.Is(err, ErrInvalidPayload) {
				t.Fatalf("error = %v, want ErrInvalidPayload", err)
			}
		})
	}
}

func TestWorkerInitDecodeBounds(t *testing.T) {
	// Major/minor, no features, zero limits, pane id, then a declared argument
	// count with no argument bytes.
	enc := &encBuf{}
	enc.u16(1)
	enc.u16(0)
	enc.u16(0) // features
	enc.limits(Limits{})
	enc.u64(1)
	_ = enc.str("/bin/sh")
	enc.u16(MaxArgs + 1)
	if _, err := DecodeWorkerInit(enc.b); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", err)
	}
}

func TestWorkerFatalInvalidUTF8(t *testing.T) {
	payload, err := (&WorkerFatal{Code: CodeInternal, Message: "boom"}).Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	payload[len(payload)-1] = 0xff
	if _, err := DecodeWorkerFatal(payload); !errors.Is(err, ErrInvalidUTF8) {
		t.Fatalf("error = %v, want ErrInvalidUTF8", err)
	}
}

func TestPaneEventRoundTrip(t *testing.T) {
	for _, want := range sampleWorkerEvents() {
		t.Run(want.Kind.String(), func(t *testing.T) {
			enc := &encBuf{}
			if err := enc.paneEvent(&want); err != nil {
				t.Fatalf("paneEvent: %v", err)
			}
			dec := newDecBuf(enc.b)
			got := dec.paneEvent()
			if dec.err != nil {
				t.Fatalf("read event: %v", dec.err)
			}
			if err := dec.finish(); err != nil {
				t.Fatalf("finish: %v", err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("event = %+v, want %+v", got, want)
			}
		})
	}
}

func TestPaneEventClipboardRequiresRequestID(t *testing.T) {
	ev := PaneEvent{Kind: EventClipboard, Selection: "c", Data: "aGVsbG8="}
	if _, err := (&WorkerEvent{PaneID: 1, Event: ev}).Encode(); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("encode error = %v, want ErrInvalidPayload", err)
	}

	enc := &encBuf{}
	enc.u64(1)
	enc.u8(uint8(EventClipboard))
	enc.u64(0)
	_ = enc.str("c")
	_ = enc.str("aGVsbG8=")
	enc.boolean(false)
	if _, err := DecodeWorkerEvent(enc.b); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("decode error = %v, want ErrInvalidPayload", err)
	}
}

func TestPaneEventImagePayload(t *testing.T) {
	if _, err := (&WorkerEvent{PaneID: 1, Event: PaneEvent{Kind: EventImage}}).Encode(); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("encode without payload error = %v, want ErrInvalidPayload", err)
	}
	enc := &encBuf{}
	enc.u64(1)
	enc.u8(uint8(EventImage))
	if _, err := DecodeWorkerEvent(enc.b); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("decode truncated error = %v, want ErrInvalidPayload", err)
	}
	payload, err := (&WorkerEvent{PaneID: 1, Event: PaneEvent{Kind: EventImage, Image: &ImagePayload{
		Action: vt.ImagePut, Key: 2, Format: "rgba", Data: []byte{1, 2, 3, 4}, Width: 1, Height: 1,
	}}}).Encode()
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	back, err := DecodeWorkerEvent(payload)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	ev := back.Event
	if ev.Image == nil || ev.Image.Key != 2 || ev.Image.Width != 1 || len(ev.Image.Data) != 4 {
		t.Fatalf("decoded image = %+v", ev.Image)
	}
}

func TestPaneEventUnknownKind(t *testing.T) {
	enc := &encBuf{}
	enc.u64(1)
	enc.u8(200)
	if _, err := DecodeWorkerEvent(enc.b); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("error = %v, want ErrInvalidPayload", err)
	}
}

func TestAgentStateString(t *testing.T) {
	cases := map[AgentState]string{
		AgentUnknown: "unknown",
		AgentIdle:    "idle",
		AgentWorking: "working",
		AgentWaiting: "waiting",
		AgentError:   "error",
	}
	for state, want := range cases {
		if got := state.String(); got != want {
			t.Fatalf("%d String = %q, want %q", state, got, want)
		}
	}
	if got := AgentState(99).String(); got != "AgentState(99)" {
		t.Fatalf("String = %q", got)
	}
}

func TestEventKindString(t *testing.T) {
	if got := EventProgramStatus.String(); got != "program-status" {
		t.Fatalf("String = %q", got)
	}
	if got := EventClipboard.String(); got != "clipboard" {
		t.Fatalf("String = %q", got)
	}
	if got := EventKind(200).String(); got != "EventKind(200)" {
		t.Fatalf("String = %q", got)
	}
}

func TestDecodeMessageRejectsOversizePayload(t *testing.T) {
	payload := make([]byte, MaxFrame)
	if _, err := DecodeMessage(TypeWorkerShutdown, payload); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("error = %v, want ErrFrameTooLarge", err)
	}
}

func FuzzDecodeWorkerMessage(f *testing.F) {
	f.Add([]byte(nil))
	f.Add([]byte{0})
	f.Add([]byte{0xff, 0xfe, 0xfd})
	messageTypes := []MessageType{
		TypeWorkerInit,
		TypeWorkerReady,
		TypeWorkerInput,
		TypeWorkerResize,
		TypeWorkerSnapshotRequest,
		TypeWorkerHistoryRequest,
		TypeWorkerPolicyReply,
		TypeWorkerSetInterest,
		TypeWorkerShutdown,
		TypeWorkerFull,
		TypeWorkerDamage,
		TypeWorkerRows,
		TypeWorkerState,
		TypeWorkerEvent,
		TypeWorkerExit,
		TypeWorkerError,
		TypeWorkerFatal,
		TypeWorkerPreviewRequest,
		TypeWorkerPreview,
		TypeWorkerProgram,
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
