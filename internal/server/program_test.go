package server

import (
	"strings"
	"testing"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/core"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/vt"
)

func dialProgram(t *testing.T, path string) *client.Conn {
	t.Helper()
	c, err := client.Dial(path, protocol.Hello{
		ClientName: "test-program",
		AttachMode: protocol.AttachController,
		Grid:       protocol.GridSize{Cols: 80, Rows: 24},
		CellPx:     protocol.CellSize{W: 8, H: 16},
		Features: []protocol.Feature{
			{Name: protocol.FeatureProgramStatus, Version: 1},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestProgramStatusEventAndAggregate(t *testing.T) {
	path := shortSocket(t)
	msg := "Approve deploy to eu-west?"
	// base64 of msg, computed inline to keep the shell script readable.
	const encoded = "QXBwcm92ZSBkZXBsb3kgdG8gZXUtd2VzdD8="
	if b64String(msg) != encoded {
		t.Fatalf("test base64 drift: %q", b64String(msg))
	}
	s, err := Start(Options{
		Path:        path,
		CoreVersion: "test",
		Session: protocol.WorkerSessionConfig{
			Name: "/bin/sh",
			Args: []string{"-c", "printf '\\033]7501;state=blocked:kind=permission:app=deploy:msg=" + encoded + "\\033\\\\'; sleep 10"},
		},
		NewWorker: NewProcessWorker,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	c := dialProgram(t, path)
	if err := c.Send(&protocol.CreateSession{Name: "agent", Grid: protocol.GridSize{Cols: 40, Rows: 10}, CellPx: protocol.CellSize{W: 8, H: 16}}); err != nil {
		t.Fatal(err)
	}
	att := readUntil[*protocol.Attached](t, c)
	pane := core.PaneID(att.PaneIDs[0])

	// The applied report reaches an attached feature client as an event.
	ev := readUntil[*protocol.Event](t, c)
	if ev.Event.Kind != protocol.EventProgramStatus || ev.Event.Program == nil {
		t.Fatalf("event = %+v", ev.Event)
	}
	if p := ev.Event.Program; p.State != vt.ProgramBlocked || p.Kind != "permission" || p.App != "deploy" || p.Msg != msg {
		t.Fatalf("program event = %+v", p)
	}
	if info, ok := s.Workspace().Pane(pane); !ok || info.State != core.PaneRunning {
		t.Fatalf("pane = %+v, %v", info, ok)
	}

	if err := c.Send(&protocol.ListSessionProgram{}); err != nil {
		t.Fatal(err)
	}
	list := readUntil[*protocol.SessionProgramList](t, c)
	if len(list.Sessions) != 1 {
		t.Fatalf("aggregate = %+v", list.Sessions)
	}
	agg := list.Sessions[0]
	if agg.SessionID != att.SessionID || !agg.HasState || agg.State != vt.ProgramBlocked ||
		agg.Kind != "permission" || agg.App != "deploy" || agg.Msg != msg || agg.Blocked != 1 {
		t.Fatalf("aggregate = %+v", agg)
	}

	// A client that attaches later gets the cached record replayed, because
	// full pane snapshots do not carry program status.
	late := dialProgram(t, path)
	if err := late.Send(&protocol.Attach{
		SessionID: att.SessionID, Mode: protocol.AttachObserver,
		Grid: protocol.GridSize{Cols: 80, Rows: 24}, CellPx: protocol.CellSize{W: 8, H: 16},
	}); err != nil {
		t.Fatal(err)
	}
	replay := readUntil[*protocol.Event](t, late)
	if replay.Event.Kind != protocol.EventProgramStatus || replay.Event.Program == nil ||
		replay.Event.Program.State != vt.ProgramBlocked || replay.Event.Program.Msg != msg {
		t.Fatalf("replayed event = %+v", replay.Event)
	}

	// A client without the feature is refused rather than silently empty.
	plain := dialTest(t, path)
	if err := plain.Send(&protocol.ListSessionProgram{}); err != nil {
		t.Fatal(err)
	}
	perr := readUntil[*protocol.Error](t, plain)
	if perr.Code != protocol.CodeUnsupportedFeature {
		t.Fatalf("error = %+v", perr)
	}
}

// b64String encodes UTF-8 text for the shell script above.
func b64String(s string) string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	var b strings.Builder
	data := []byte(s)
	for i := 0; i < len(data); i += 3 {
		var n uint32
		rem := len(data) - i
		n = uint32(data[i]) << 16
		if rem > 1 {
			n |= uint32(data[i+1]) << 8
		}
		if rem > 2 {
			n |= uint32(data[i+2])
		}
		b.WriteByte(alphabet[n>>18&0x3f])
		b.WriteByte(alphabet[n>>12&0x3f])
		if rem > 1 {
			b.WriteByte(alphabet[n>>6&0x3f])
		} else {
			b.WriteByte('=')
		}
		if rem > 2 {
			b.WriteByte(alphabet[n&0x3f])
		} else {
			b.WriteByte('=')
		}
	}
	return b.String()
}
