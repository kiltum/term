package protocol

// Identifiers are assigned by the core and are never reused within one core
// lifetime. A restarted core starts a new epoch, so clients must not assume
// identity across cores. The zero value means "none" or, in HELLO, "assign one".
type (
	// SessionID identifies a persistent workspace with tabs and panes.
	SessionID uint64
	// TabID identifies a split tree of panes.
	TabID uint64
	// PaneID identifies one PTY and one terminal screen.
	PaneID uint64
	// ClientID identifies one UI connection.
	ClientID uint64
	// NodeID identifies an internal split-tree node for SET_RATIO.
	NodeID uint64
	// RequestID correlates a policy request with its reply or error.
	RequestID uint64
)

// GridSize is a terminal grid in cells.
type GridSize struct {
	// Cols is the column count.
	Cols uint16
	// Rows is the row count.
	Rows uint16
}

// CellSize is one cell in device pixels. It is a controller hint for renderer
// layout and XTWINOPS, not terminal state.
type CellSize struct {
	// W is the cell width in device pixels.
	W uint16
	// H is the cell height in device pixels.
	H uint16
}

// AttachMode selects what a client may do with a session.
type AttachMode uint8

// Attach modes.
const (
	// AttachController allows input, resize and active-pane changes.
	AttachController AttachMode = 0
	// AttachObserver allows read-only snapshots.
	AttachObserver AttachMode = 1
	// AttachInput allows input but no resize or topology changes. It is gated
	// by the shared-session feature.
	AttachInput AttachMode = 2
	// AttachInteractive is AttachController for a shared session: input and
	// resize, with more than one such client allowed. It is gated by the
	// shared-session feature.
	AttachInteractive AttachMode = 3
	// AttachTransfer attaches only to authorize file transfer. It receives no
	// snapshots and no damage stream. It is gated by file-transfer.
	AttachTransfer AttachMode = 4
)

// Valid reports whether the mode is known to this protocol version.
func (m AttachMode) Valid() bool { return m <= AttachTransfer }

// Input reports whether the mode may send input to panes.
func (m AttachMode) Input() bool {
	return m == AttachController || m == AttachInput || m == AttachInteractive
}

// Resize reports whether the mode may resize panes and change topology. More
// than one such client may be attached when shared-session is negotiated.
func (m AttachMode) Resize() bool { return m == AttachController || m == AttachInteractive }

// Transfer reports whether the mode may use the file-transfer feature.
func (m AttachMode) Transfer() bool {
	return m == AttachController || m == AttachInput || m == AttachInteractive || m == AttachTransfer
}

// SplitDirection is the direction a new pane is placed relative to its source.
type SplitDirection uint8

// Split directions.
const (
	// SplitRight places the new pane to the right.
	SplitRight SplitDirection = 0
	// SplitDown places the new pane below.
	SplitDown SplitDirection = 1
)

// RGB is one color in the protocol's base color space.
type RGB struct {
	// R is the red channel.
	R uint8
	// G is the green channel.
	G uint8
	// B is the blue channel.
	B uint8
}

// QueryBaseline is the controller client's base colors, palette and cursor
// defaults. The core uses it only to answer application color and cursor
// queries (OSC 4/10/11/12 and DECRQSS); it is not rendering configuration and
// is never sent to another client.
type QueryBaseline struct {
	// Foreground is the base default foreground.
	Foreground RGB
	// Background is the base default background.
	Background RGB
	// Cursor is the base cursor color.
	Cursor RGB
	// Palette is the base 256-entry palette. Unset application entries fall
	// back to these values for query replies.
	Palette [256]RGB
	// CursorStyle is the default DECSCUSR style (0 means the terminal
	// default).
	CursorStyle uint8
	// CursorBlink is the default cursor blink state.
	CursorBlink bool
}

// PaneLiveness is the lifecycle state reported by PANE_CHANGED.
type PaneLiveness uint8

// Pane liveness states.
const (
	// PaneRunning means the pane's worker and child are alive.
	PaneRunning PaneLiveness = 0
	// PaneExited means the child exited normally.
	PaneExited PaneLiveness = 1
	// PaneCrashed means the worker or child failed unexpectedly.
	PaneCrashed PaneLiveness = 2
)

// TopologyNode is one node of a tab's split tree. A leaf has a non-zero PaneID
// and no children. A split has a non-zero NodeID, at least two children, a
// direction and a ratio in basis points (0..10000).
type TopologyNode struct {
	// NodeID addresses the node for SET_RATIO. Split nodes must set it.
	NodeID NodeID
	// PaneID is non-zero for a leaf.
	PaneID PaneID
	// Direction is the split direction for a split node.
	Direction SplitDirection
	// Ratio is the split ratio in basis points (0..10000).
	Ratio uint16
	// Children holds the sub-trees of a split node.
	Children []TopologyNode
}

// TabTopology is one tab in ATTACHED and TOPOLOGY: its split tree and the
// active pane inside it.
type TabTopology struct {
	// TabID identifies the tab. It is non-zero and unique within a session.
	TabID TabID
	// Root is the tab's split tree.
	Root TopologyNode
	// ActivePane is the tab's active pane, or zero when none is active. When
	// non-zero it must name a pane present in Root.
	ActivePane PaneID
}

// SessionSummary describes a session in SESSION_LIST and HELLO_OK.
type SessionSummary struct {
	// ID is the session identifier.
	ID SessionID
	// Name is the display name.
	Name string
	// Tabs is the number of tabs.
	Tabs uint16
	// Panes is the number of panes.
	Panes uint16
	// Controllers is the number of attached controller clients.
	Controllers uint16
}

// ShutdownMode selects what a SHUTDOWN command ends.
type ShutdownMode uint8

// Shutdown modes.
const (
	// ShutdownAll ends every session and exits the core.
	ShutdownAll ShutdownMode = 0
)
