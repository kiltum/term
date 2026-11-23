package protocol

import "fmt"

// Topology node kinds on the wire.
const (
	topologyLeaf  uint8 = 0
	topologySplit uint8 = 1
)

// minTopologyNodeBytes is the smallest node: kind, node id and pane id. A
// decoder bounds a declared child count by the bytes that remain before
// allocating a slice for it.
const minTopologyNodeBytes = 1 + 8 + 8

// appendTopologyNode encodes one node recursively. Split nodes must have a
// non-zero NodeID and at least two children; leaves must have a non-zero PaneID
// and no children.
func appendTopologyNode(enc *encBuf, node *TopologyNode, depth int, nodes *int) error {
	if depth > MaxTopologyDepth {
		return fmt.Errorf("%w: topology depth exceeds %d", ErrInvalidPayload, MaxTopologyDepth)
	}
	*nodes++
	if *nodes > MaxTopologyNodes {
		return fmt.Errorf("%w: topology node count exceeds %d", ErrInvalidPayload, MaxTopologyNodes)
	}

	if node.PaneID != 0 {
		if len(node.Children) != 0 {
			return fmt.Errorf("%w: leaf pane %d has children", ErrInvalidPayload, node.PaneID)
		}
		enc.u8(topologyLeaf)
		enc.u64(uint64(node.NodeID))
		enc.u64(uint64(node.PaneID))
		return nil
	}

	if node.NodeID == 0 {
		return fmt.Errorf("%w: split node has no id", ErrInvalidPayload)
	}
	if node.Direction > SplitDown {
		return fmt.Errorf("%w: split direction %d", ErrInvalidPayload, node.Direction)
	}
	if len(node.Children) < 2 {
		return fmt.Errorf("%w: split node with %d children", ErrInvalidPayload, len(node.Children))
	}
	if len(node.Children) > MaxTopologyNodes {
		return fmt.Errorf("%w: split node with %d children", ErrInvalidPayload, len(node.Children))
	}

	enc.u8(topologySplit)
	enc.u64(uint64(node.NodeID))
	enc.u8(uint8(node.Direction))
	enc.u16(node.Ratio)
	enc.u16(uint16(len(node.Children)))
	for i := range node.Children {
		if err := appendTopologyNode(enc, &node.Children[i], depth+1, nodes); err != nil {
			return err
		}
	}
	return nil
}

// readTopologyNode decodes one node recursively, enforcing depth and node
// budgets before allocating child slices.
func readTopologyNode(dec *decBuf, depth int, nodes *int) TopologyNode {
	if depth > MaxTopologyDepth {
		dec.fail(fmt.Errorf("%w: topology depth exceeds %d", ErrInvalidPayload, MaxTopologyDepth))
		return TopologyNode{}
	}
	*nodes++
	if *nodes > MaxTopologyNodes {
		dec.fail(fmt.Errorf("%w: topology node count exceeds %d", ErrInvalidPayload, MaxTopologyNodes))
		return TopologyNode{}
	}

	switch dec.u8() {
	case topologyLeaf:
		node := TopologyNode{
			NodeID: NodeID(dec.u64()),
			PaneID: PaneID(dec.u64()),
		}
		if dec.err == nil && node.PaneID == 0 {
			dec.fail(fmt.Errorf("%w: leaf node has no pane", ErrInvalidPayload))
		}
		return node

	case topologySplit:
		node := TopologyNode{
			NodeID:    NodeID(dec.u64()),
			Direction: SplitDirection(dec.u8()),
			Ratio:     dec.u16(),
		}
		if dec.err == nil && node.NodeID == 0 {
			dec.fail(fmt.Errorf("%w: split node has no id", ErrInvalidPayload))
		}
		if dec.err == nil && node.Direction > SplitDown {
			dec.fail(fmt.Errorf("%w: split direction %d", ErrInvalidPayload, node.Direction))
		}
		count := int(dec.u16())
		if dec.err != nil {
			return TopologyNode{}
		}
		if count < 2 {
			dec.fail(fmt.Errorf("%w: split node with %d children", ErrInvalidPayload, count))
			return TopologyNode{}
		}
		if count > MaxTopologyNodes {
			dec.fail(fmt.Errorf("%w: split node with %d children", ErrInvalidPayload, count))
			return TopologyNode{}
		}
		if count > (len(dec.b)-dec.off)/minTopologyNodeBytes {
			dec.fail(fmt.Errorf("%w: split node with %d children exceeds remaining bytes", ErrInvalidPayload, count))
			return TopologyNode{}
		}
		node.Children = make([]TopologyNode, 0, count)
		for i := 0; i < count; i++ {
			node.Children = append(node.Children, readTopologyNode(dec, depth+1, nodes))
			if dec.err != nil {
				return TopologyNode{}
			}
		}
		return node

	default:
		dec.fail(fmt.Errorf("%w: unknown topology node kind", ErrInvalidPayload))
		return TopologyNode{}
	}
}

// topologyHasPane reports whether pane appears in root. It walks iteratively so
// a deep or over-large tree cannot overflow the caller's stack before
// appendTopologyNode/readTopologyNode report the real bound violation.
func topologyHasPane(root *TopologyNode, pane PaneID) bool {
	if root == nil || pane == 0 {
		return false
	}
	stack := make([]*TopologyNode, 0, 16)
	stack = append(stack, root)
	seen := 0
	for len(stack) > 0 {
		node := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		seen++
		if seen > MaxTopologyNodes {
			return false
		}
		if node.PaneID != 0 {
			if node.PaneID == pane {
				return true
			}
			continue
		}
		for i := range node.Children {
			stack = append(stack, &node.Children[i])
		}
	}
	return false
}

// validateTabs checks the tab list invariants shared by ATTACHED and TOPOLOGY:
// the count is bounded, every tab id is non-zero and unique, an active pane
// belongs to its tab, and a non-zero active tab is in the list.
func validateTabs(tabs []TabTopology, activeTab TabID) error {
	if len(tabs) > MaxTabs {
		return fmt.Errorf("%w: tab count %d exceeds %d", ErrInvalidPayload, len(tabs), MaxTabs)
	}
	seen := make(map[TabID]struct{}, len(tabs))
	for i := range tabs {
		tab := &tabs[i]
		if tab.TabID == 0 {
			return fmt.Errorf("%w: tab %d has no id", ErrInvalidPayload, i)
		}
		if _, ok := seen[tab.TabID]; ok {
			return fmt.Errorf("%w: duplicate tab id %d", ErrInvalidPayload, tab.TabID)
		}
		seen[tab.TabID] = struct{}{}
		if tab.ActivePane != 0 && !topologyHasPane(&tab.Root, tab.ActivePane) {
			return fmt.Errorf("%w: tab %d active pane %d is not in its split tree", ErrInvalidPayload, tab.TabID, tab.ActivePane)
		}
	}
	if activeTab != 0 {
		if _, ok := seen[activeTab]; !ok {
			return fmt.Errorf("%w: active tab %d is not in the tab list", ErrInvalidPayload, activeTab)
		}
	}
	return nil
}

// appendTabs writes a bounded tab list followed by the active tab id. The node
// budget is shared across tabs so one message cannot carry more than
// MaxTopologyNodes topology nodes.
func (e *encBuf) appendTabs(tabs []TabTopology, activeTab TabID) error {
	if err := validateTabs(tabs, activeTab); err != nil {
		return err
	}
	e.u16(uint16(len(tabs)))
	nodes := 0
	for i := range tabs {
		tab := &tabs[i]
		e.u64(uint64(tab.TabID))
		if err := appendTopologyNode(e, &tab.Root, 0, &nodes); err != nil {
			return err
		}
		e.u64(uint64(tab.ActivePane))
	}
	e.u64(uint64(activeTab))
	return nil
}

// readTabs reads a bounded tab list and the active tab id.
func (d *decBuf) readTabs() ([]TabTopology, TabID) {
	count := int(d.u16())
	if d.err != nil {
		return nil, 0
	}
	if count > MaxTabs {
		d.fail(fmt.Errorf("%w: tab count %d exceeds %d", ErrInvalidPayload, count, MaxTabs))
		return nil, 0
	}
	if count > (len(d.b)-d.off)/minTabBytes {
		d.fail(fmt.Errorf("%w: tab count %d exceeds remaining bytes", ErrInvalidPayload, count))
		return nil, 0
	}
	var tabs []TabTopology
	if count > 0 {
		tabs = make([]TabTopology, 0, count)
	}
	nodes := 0
	for i := 0; i < count; i++ {
		var tab TabTopology
		tab.TabID = TabID(d.u64())
		if d.err != nil {
			return nil, 0
		}
		if tab.TabID == 0 {
			d.fail(fmt.Errorf("%w: tab %d has no id", ErrInvalidPayload, i))
			return nil, 0
		}
		tab.Root = readTopologyNode(d, 0, &nodes)
		tab.ActivePane = PaneID(d.u64())
		if d.err != nil {
			return nil, 0
		}
		tabs = append(tabs, tab)
	}
	activeTab := TabID(d.u64())
	if d.err != nil {
		return nil, 0
	}
	if err := validateTabs(tabs, activeTab); err != nil {
		d.fail(err)
		return nil, 0
	}
	return tabs, activeTab
}
