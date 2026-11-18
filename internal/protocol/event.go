package protocol

import (
	"fmt"

	"github.com/kiltum/term/vt"
)

// EventKind identifies a terminal side effect carried by a worker event. The
// numeric assignments are part of the wire format and are stable.
type EventKind uint8

// Terminal event kinds.
const (
	// EventTitle sets the window and icon title (OSC 0).
	EventTitle EventKind = 1
	// EventIconTitle sets only the icon title (OSC 1).
	EventIconTitle EventKind = 2
	// EventBell requests bell feedback.
	EventBell EventKind = 3
	// EventCWD reports the working directory (OSC 7).
	EventCWD EventKind = 4
	// EventNotification requests a desktop notification (OSC 9/777).
	EventNotification EventKind = 5
	// EventClipboard requests a clipboard policy decision (OSC 52).
	EventClipboard EventKind = 6
	// EventShellIntegration reports an OSC 133 prompt mark.
	EventShellIntegration EventKind = 7
	// EventPointerShape requests a pointer shape (OSC 22).
	EventPointerShape EventKind = 8
	// EventFont requests a font change (OSC 50).
	EventFont EventKind = 9
	// EventAgentStatus reports an agent status update. The wire type is defined
	// here; mapping terminal input to it is deferred to the worker milestone.
	EventAgentStatus EventKind = 10
	// EventImage carries an inline-image action: put, delete, move, animation
	// frame/control or a virtual-placeholder source.
	EventImage EventKind = 11
	// EventProgramStatus carries one OSC 7501 record change. It is gated by
	// the "program-status" feature.
	EventProgramStatus EventKind = 12
)

// String returns the symbolic event kind name, or its numeric value for an
// unassigned kind.
func (k EventKind) String() string {
	switch k {
	case EventTitle:
		return "title"
	case EventIconTitle:
		return "icon-title"
	case EventBell:
		return "bell"
	case EventCWD:
		return "cwd"
	case EventNotification:
		return "notification"
	case EventClipboard:
		return "clipboard"
	case EventShellIntegration:
		return "shell-integration"
	case EventPointerShape:
		return "pointer-shape"
	case EventFont:
		return "font"
	case EventAgentStatus:
		return "agent-status"
	case EventImage:
		return "image"
	case EventProgramStatus:
		return "program-status"
	default:
		return fmt.Sprintf("EventKind(%d)", uint8(k))
	}
}

// AgentState is the status an agent reports through an EventAgentStatus event.
type AgentState uint8

// Agent status states.
const (
	// AgentUnknown means no status was reported.
	AgentUnknown AgentState = 0
	// AgentIdle means the agent is waiting for input.
	AgentIdle AgentState = 1
	// AgentWorking means the agent is running.
	AgentWorking AgentState = 2
	// AgentWaiting means the agent needs user attention.
	AgentWaiting AgentState = 3
	// AgentError means the agent failed.
	AgentError AgentState = 4
)

// String returns the lower-case agent state name.
func (s AgentState) String() string {
	switch s {
	case AgentUnknown:
		return "unknown"
	case AgentIdle:
		return "idle"
	case AgentWorking:
		return "working"
	case AgentWaiting:
		return "waiting"
	case AgentError:
		return "error"
	default:
		return fmt.Sprintf("AgentState(%d)", uint8(s))
	}
}

// PaneEvent is the presentation-neutral envelope for a terminal side effect.
// Fields not used by a particular Kind are zero and are not written on the
// wire, so an event never carries unrelated screen state.
//
// A clipboard request carries a non-zero RequestID; the receiver answers it
// with a WORKER_POLICY_REPLY (core/worker) or POLICY_REPLY (client/core). All
// other baseline events are one-way.
type PaneEvent struct {
	// Kind selects the event and its payload fields.
	Kind EventKind
	// RequestID correlates a clipboard request with its policy reply.
	RequestID RequestID
	// Text carries a title, cwd, pointer shape, font name or agent text.
	Text string
	// Title and Body carry a notification.
	Title string
	Body  string
	// Selection and Data carry a clipboard write; Query marks an OSC 52 read,
	// which the terminal denies.
	Selection string
	Data      string
	Query     bool
	// PromptKind and ExitCode carry an OSC 133 prompt mark. ExitCode is -1
	// when the sequence did not include one.
	PromptKind byte
	ExitCode   int32
	// AgentState is set for EventAgentStatus.
	AgentState AgentState
	// Image is set for EventImage.
	Image *ImagePayload
	// Program is set for EventProgramStatus.
	Program *ProgramStatus
}

// ImagePayload is one inline-image action from a worker. The core validates
// the protocol and computes the cell span; decoding pixels is the client's
// job.
type ImagePayload struct {
	Action vt.ImageAction

	Key, ID, PlacementID uint32

	// Data is the encoded image file or raw pixels; Format is "auto", "png",
	// "rgb" or "rgba".
	Data   []byte
	Format string

	Width, Height, DisplayWidth, DisplayHeight int
	Cols, Rows, Column, DocumentRow            int
	XOffset, YOffset, Z                        int

	Frame, CurrentFrame, FrameGap  int
	ImageWidth, ImageHeight        int
	FrameX, FrameY, FrameW, FrameH int
	Play, Loop                     int
}

func validImageAction(a vt.ImageAction) bool {
	return a >= vt.ImagePut && a <= vt.ImageVirtual
}

// paneEvent appends one event envelope.
func (e *encBuf) paneEvent(ev *PaneEvent) error {
	e.u8(uint8(ev.Kind))
	switch ev.Kind {
	case EventTitle, EventIconTitle, EventCWD, EventPointerShape, EventFont:
		return e.strLimit(ev.Text, MaxEventTextLen)

	case EventBell:
		return nil

	case EventNotification:
		if err := e.strLimit(ev.Title, MaxTitleLen); err != nil {
			return err
		}
		return e.strLimit(ev.Body, MaxNotificationBodyLen)

	case EventClipboard:
		if ev.RequestID == 0 {
			return fmt.Errorf("%w: clipboard event without request id", ErrInvalidPayload)
		}
		e.u64(uint64(ev.RequestID))
		if err := e.strLimit(ev.Selection, MaxEventTextLen); err != nil {
			return err
		}
		if err := e.strLimit(ev.Data, MaxClipboardDataLen); err != nil {
			return err
		}
		e.boolean(ev.Query)
		return nil

	case EventShellIntegration:
		e.u8(ev.PromptKind)
		e.i32(ev.ExitCode)
		return nil

	case EventAgentStatus:
		if ev.AgentState > AgentError {
			return fmt.Errorf("%w: agent state %d", ErrInvalidPayload, ev.AgentState)
		}
		e.u8(uint8(ev.AgentState))
		return e.strLimit(ev.Text, MaxEventTextLen)

	case EventProgramStatus:
		return e.programStatus(ev.Program)

	case EventImage:
		im := ev.Image
		if im == nil || !validImageAction(im.Action) {
			return fmt.Errorf("%w: image event", ErrInvalidPayload)
		}
		if len(im.Data) > int(MaxImagePayload) {
			return fmt.Errorf("%w: image payload %d exceeds %d", ErrInvalidPayload, len(im.Data), MaxImagePayload)
		}
		e.u8(uint8(im.Action))
		e.u32(im.Key)
		e.u32(im.ID)
		e.u32(im.PlacementID)
		if err := e.strLimit(im.Format, MaxEventTextLen); err != nil {
			return err
		}
		if err := e.bytes(im.Data); err != nil {
			return err
		}
		for _, v := range []int{
			im.Width, im.Height, im.DisplayWidth, im.DisplayHeight,
			im.Cols, im.Rows, im.Column, im.DocumentRow,
			im.XOffset, im.YOffset, im.Z,
			im.Frame, im.CurrentFrame, im.FrameGap,
			im.ImageWidth, im.ImageHeight,
			im.FrameX, im.FrameY, im.FrameW, im.FrameH,
			im.Play, im.Loop,
		} {
			e.i32(int32(v))
		}
		return nil

	default:
		return fmt.Errorf("%w: event kind %d", ErrInvalidPayload, ev.Kind)
	}
}

// paneEvent reads one event envelope.
func (d *decBuf) paneEvent() PaneEvent {
	var ev PaneEvent
	ev.Kind = EventKind(d.u8())
	if d.err != nil {
		return PaneEvent{}
	}
	switch ev.Kind {
	case EventTitle, EventIconTitle, EventCWD, EventPointerShape, EventFont:
		ev.Text = d.str(MaxEventTextLen)

	case EventBell:

	case EventNotification:
		ev.Title = d.str(MaxTitleLen)
		ev.Body = d.str(MaxNotificationBodyLen)

	case EventClipboard:
		ev.RequestID = RequestID(d.u64())
		ev.Selection = d.str(MaxEventTextLen)
		ev.Data = d.str(MaxClipboardDataLen)
		ev.Query = d.boolean()
		if d.err == nil && ev.RequestID == 0 {
			d.fail(fmt.Errorf("%w: clipboard event without request id", ErrInvalidPayload))
		}

	case EventShellIntegration:
		ev.PromptKind = d.u8()
		ev.ExitCode = d.i32()

	case EventAgentStatus:
		state := d.u8()
		ev.Text = d.str(MaxEventTextLen)
		if d.err == nil && AgentState(state) > AgentError {
			d.fail(fmt.Errorf("%w: agent state %d", ErrInvalidPayload, state))
		}
		ev.AgentState = AgentState(state)

	case EventProgramStatus:
		ev.Program = d.programStatus()

	case EventImage:
		im := &ImagePayload{Action: vt.ImageAction(d.u8())}
		im.Key = d.u32()
		im.ID = d.u32()
		im.PlacementID = d.u32()
		im.Format = d.str(MaxEventTextLen)
		im.Data = d.bytes()
		ints := []*int{
			&im.Width, &im.Height, &im.DisplayWidth, &im.DisplayHeight,
			&im.Cols, &im.Rows, &im.Column, &im.DocumentRow,
			&im.XOffset, &im.YOffset, &im.Z,
			&im.Frame, &im.CurrentFrame, &im.FrameGap,
			&im.ImageWidth, &im.ImageHeight,
			&im.FrameX, &im.FrameY, &im.FrameW, &im.FrameH,
			&im.Play, &im.Loop,
		}
		for _, dst := range ints {
			*dst = int(d.i32())
		}
		if d.err == nil {
			if !validImageAction(im.Action) {
				d.fail(fmt.Errorf("%w: image action %d", ErrInvalidPayload, im.Action))
			} else if len(im.Data) > int(MaxImagePayload) {
				d.fail(fmt.Errorf("%w: image payload %d exceeds %d", ErrInvalidPayload, len(im.Data), MaxImagePayload))
			}
		}
		ev.Image = im

	default:
		d.fail(fmt.Errorf("%w: event kind %d", ErrInvalidPayload, ev.Kind))
	}
	if d.err != nil {
		return PaneEvent{}
	}
	return ev
}
