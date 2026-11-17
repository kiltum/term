package core

import "strconv"

// SessionID identifies a workspace session. It is allocated by a Workspace and
// is unique for that workspace's lifetime. Zero is never a valid ID.
type SessionID uint64

// TabID identifies a tab inside a session. Zero is never a valid ID.
type TabID uint64

// PaneID identifies a pane inside a tab. Zero is never a valid ID.
type PaneID uint64

// ClientID identifies an attached client. Zero is never a valid ID.
type ClientID uint64

// NodeID identifies an internal split node. Leaf nodes have no NodeID; the
// pane is identified by PaneID. Zero is never a valid ID.
type NodeID uint64

// String returns the ID in a stable, human-readable form for logs and errors.
func (id SessionID) String() string {
	return formatID("session", uint64(id))
}

// String returns the ID in a stable, human-readable form for logs and errors.
func (id TabID) String() string {
	return formatID("tab", uint64(id))
}

// String returns the ID in a stable, human-readable form for logs and errors.
func (id PaneID) String() string {
	return formatID("pane", uint64(id))
}

// String returns the ID in a stable, human-readable form for logs and errors.
func (id ClientID) String() string {
	return formatID("client", uint64(id))
}

// String returns the ID in a stable, human-readable form for logs and errors.
func (id NodeID) String() string {
	return formatID("node", uint64(id))
}

// formatID builds the shared ID string form.
func formatID(kind string, id uint64) string {
	return kind + "-" + strconv.FormatUint(id, 10)
}

// idAllocator hands out monotonically increasing IDs per kind. A Workspace
// owns one allocator, so the counters are scoped to one core epoch.
type idAllocator struct {
	session uint64
	tab     uint64
	pane    uint64
	client  uint64
	node    uint64
}

// next returns the next value for a counter. It refuses to wrap into zero,
// which is reserved for "no ID".
func next(counter *uint64) (uint64, error) {
	if *counter == ^uint64(0) {
		return 0, ErrIDExhausted
	}
	*counter++
	return *counter, nil
}

func (a *idAllocator) nextSession() (SessionID, error) {
	id, err := next(&a.session)
	return SessionID(id), err
}

func (a *idAllocator) nextTab() (TabID, error) {
	id, err := next(&a.tab)
	return TabID(id), err
}

func (a *idAllocator) nextPane() (PaneID, error) {
	id, err := next(&a.pane)
	return PaneID(id), err
}

func (a *idAllocator) nextClient() (ClientID, error) {
	id, err := next(&a.client)
	return ClientID(id), err
}

func (a *idAllocator) nextNode() (NodeID, error) {
	id, err := next(&a.node)
	return NodeID(id), err
}
