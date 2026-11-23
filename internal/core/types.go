package core

// PaneState is the liveness state of a pane.
type PaneState uint8

// Pane liveness states. Starting and running are live; exited and crashed are
// unhealthy but remain in the topology until closed or reaped.
const (
	// PaneStarting is a pane whose worker has not reported ready yet.
	PaneStarting PaneState = iota
	// PaneRunning is a pane whose worker and child are running.
	PaneRunning
	// PaneExited is a pane whose child exited normally.
	PaneExited
	// PaneCrashed is a pane whose worker or connection failed unexpectedly.
	PaneCrashed
)

// String returns the lower-case state name used by the protocol.
func (s PaneState) String() string {
	switch s {
	case PaneStarting:
		return "starting"
	case PaneRunning:
		return "running"
	case PaneExited:
		return "exited"
	case PaneCrashed:
		return "crashed"
	default:
		return "unknown"
	}
}

// Live reports whether the pane is starting or running. A live pane is not
// necessarily healthy from the child process's point of view, but only
// exited and crashed panes are unhealthy for the core.
func (s PaneState) Live() bool {
	switch s {
	case PaneStarting, PaneRunning:
		return true
	case PaneExited, PaneCrashed:
		return false
	default:
		return false
	}
}

// Orientation is the arrangement axis of a split node.
type Orientation uint8

// Split orientations. Horizontal children are arranged left to right (a
// "split right"); vertical children are arranged top to bottom (a "split
// down").
const (
	// Horizontal places the first child to the left of the second.
	Horizontal Orientation = iota
	// Vertical places the first child above the second.
	Vertical
)

// String returns the lower-case orientation name.
func (o Orientation) String() string {
	switch o {
	case Horizontal:
		return "horizontal"
	case Vertical:
		return "vertical"
	default:
		return "unknown"
	}
}

// SplitDirection is the direction a new pane is placed relative to an existing
// pane.
type SplitDirection uint8

// Split directions accepted by SplitPane.
const (
	// SplitRight places the new pane to the right of the existing pane.
	SplitRight SplitDirection = iota
	// SplitDown places the new pane below the existing pane.
	SplitDown
)

// Orientation returns the split axis implied by the direction.
func (d SplitDirection) Orientation() Orientation {
	if d == SplitDown {
		return Vertical
	}
	return Horizontal
}

// AttachMode is the role a client takes in a session.
type AttachMode uint8

// Client attachment modes. A legacy controller owns geometry; shared-session
// attachments may include several input-capable and resize-capable clients.
const (
	// AttachController makes the client the session's controller.
	AttachController AttachMode = iota
	// AttachObserver attaches a read-only client.
	AttachObserver
	// AttachInput allows input but no resize. It is part of shared-session.
	AttachInput
	// AttachInteractive allows input and resize; several may be attached.
	AttachInteractive
	// AttachTransfer authorizes file transfer without snapshots or damage.
	AttachTransfer
)

// Valid reports whether the mode is known.
func (m AttachMode) Valid() bool { return m <= AttachTransfer }

// Input reports whether the mode may send input to panes.
func (m AttachMode) Input() bool {
	return m == AttachController || m == AttachInput || m == AttachInteractive
}

// Resize reports whether the mode may resize panes and change topology.
func (m AttachMode) Resize() bool { return m == AttachController || m == AttachInteractive }

// Transfer reports whether the mode may use file transfer.
func (m AttachMode) Transfer() bool {
	return m == AttachController || m == AttachInput || m == AttachInteractive || m == AttachTransfer
}

// String returns the lower-case mode name.
func (m AttachMode) String() string {
	switch m {
	case AttachController:
		return "controller"
	case AttachObserver:
		return "observer"
	case AttachInput:
		return "input"
	case AttachInteractive:
		return "interactive"
	case AttachTransfer:
		return "transfer"
	default:
		return "unknown"
	}
}

// Split ratio bounds and the default assigned to a new split node.
const (
	// MinRatio is the smallest fraction of space the first child may receive.
	MinRatio = 0.1
	// MaxRatio is the largest fraction of space the first child may receive.
	MaxRatio = 0.9
	// DefaultRatio is used for a newly created split node.
	DefaultRatio = 0.5
)

// Layout is an immutable snapshot of a tab's split tree. Exactly one of Pane
// and Node is set: a leaf has a nonzero Pane, while an internal split has a
// nonzero Node and both First and Second children. A zero Layout represents no
// tree.
type Layout struct {
	// Pane is the pane at a leaf, or zero for an internal split.
	Pane PaneID
	// Node is the split node ID, or zero for a leaf.
	Node NodeID
	// Orientation is the split axis of an internal node.
	Orientation Orientation
	// Ratio is the fraction of space assigned to First, in [MinRatio, MaxRatio].
	Ratio float64
	// First is the left or top child of an internal node.
	First *Layout
	// Second is the right or bottom child of an internal node.
	Second *Layout
}

// Leaf reports whether the layout is a pane leaf.
func (l Layout) Leaf() bool { return l.Pane != 0 }

// Panes returns the pane IDs in layout order: left to right, or top to bottom.
func (l Layout) Panes() []PaneID {
	var panes []PaneID
	l.walkPanes(func(id PaneID) { panes = append(panes, id) })
	return panes
}

func (l *Layout) walkPanes(fn func(PaneID)) {
	if l == nil {
		return
	}
	if l.Pane != 0 {
		fn(l.Pane)
		return
	}
	l.First.walkPanes(fn)
	l.Second.walkPanes(fn)
}

// PaneInfo is a snapshot of one pane.
type PaneInfo struct {
	ID        PaneID
	SessionID SessionID
	TabID     TabID
	// Title is the display title known to the core. The worker owns terminal
	// title content; the protocol layer forwards updates through SetPaneTitle.
	Title string
	// CWD is the working directory known to the core. The worker owns the
	// terminal's OSC 7 state; the protocol layer forwards updates through
	// SetPaneCWD.
	CWD      string
	State    PaneState
	ExitCode int
}

// Live reports whether the pane was starting or running at snapshot time.
func (p PaneInfo) Live() bool { return p.State.Live() }

// TabInfo is a snapshot of one tab and its split tree.
type TabInfo struct {
	ID         TabID
	SessionID  SessionID
	ActivePane PaneID
	Root       Layout
}

// ClientInfo is a snapshot of one attached client.
type ClientInfo struct {
	ID        ClientID
	SessionID SessionID
	Name      string
	Mode      AttachMode
}

// SessionInfo is a snapshot of one session.
type SessionInfo struct {
	ID         SessionID
	Name       string
	ActiveTab  TabID
	Controller ClientID
	Tabs       []TabInfo
	Clients    []ClientInfo
	// Panes is the total number of panes, including unhealthy ones.
	Panes int
	// LivePanes is the number of starting or running panes.
	LivePanes int
	// ActivePane is the pane whose Title and CWD are reported: the active
	// pane of the active tab, or the first pane when none is active.
	ActivePane PaneID
	// Title and CWD identify the session for pickers and listings. They come
	// from the active pane and are empty when the terminal has not set them.
	Title string
	CWD   string
}

// Healthy reports whether the session has at least one live pane. Detached
// sessions and sessions with only clients attached are still healthy.
func (s SessionInfo) Healthy() bool { return s.LivePanes > 0 }
