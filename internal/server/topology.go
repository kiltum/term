package server

import (
	"github.com/kiltum/term/internal/core"
	"github.com/kiltum/term/internal/protocol"
)

func summary(info core.SessionInfo) protocol.SessionSummary {
	controllers := uint16(0)
	for _, c := range info.Clients {
		if c.Mode == core.AttachController {
			controllers++
		}
	}
	return protocol.SessionSummary{
		ID:          protocol.SessionID(info.ID),
		Name:        displayText(info.Name, metaNameRunes),
		Tabs:        uint16(len(info.Tabs)),
		Panes:       uint16(info.Panes),
		Controllers: controllers,
	}
}

func summaries(infos []core.SessionInfo) []protocol.SessionSummary {
	out := make([]protocol.SessionSummary, len(infos))
	for i, info := range infos {
		out[i] = summary(info)
	}
	return out
}

// topologyNode converts one core layout to the wire split tree.
func topologyNode(l core.Layout) protocol.TopologyNode {
	if l.Leaf() {
		return protocol.TopologyNode{PaneID: protocol.PaneID(l.Pane)}
	}
	direction := protocol.SplitRight
	if l.Orientation == core.Vertical {
		direction = protocol.SplitDown
	}
	ratio := int(l.Ratio*10000 + 0.5)
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 10000 {
		ratio = 10000
	}
	node := protocol.TopologyNode{
		NodeID:    protocol.NodeID(l.Node),
		Direction: direction,
		Ratio:     uint16(ratio),
	}
	if l.First != nil {
		node.Children = append(node.Children, topologyNode(*l.First))
	}
	if l.Second != nil {
		node.Children = append(node.Children, topologyNode(*l.Second))
	}
	return node
}

// layoutDepth returns the nesting depth of a split tree (a leaf is depth 1).
func layoutDepth(l core.Layout) int {
	if l.Leaf() {
		return 1
	}
	depth := 0
	if l.First != nil {
		depth = layoutDepth(*l.First)
	}
	if l.Second != nil {
		if d := layoutDepth(*l.Second); d > depth {
			depth = d
		}
	}
	return depth + 1
}

// layoutNodes returns the number of nodes in a split tree.
func layoutNodes(l core.Layout) int {
	if l.Leaf() {
		return 1
	}
	nodes := 1
	if l.First != nil {
		nodes += layoutNodes(*l.First)
	}
	if l.Second != nil {
		nodes += layoutNodes(*l.Second)
	}
	return nodes
}

// paneIDs collects every pane across tabs.
func paneIDs(info core.SessionInfo) []protocol.PaneID {
	var out []protocol.PaneID
	for _, t := range info.Tabs {
		for _, p := range t.Root.Panes() {
			out = append(out, protocol.PaneID(p))
		}
	}
	return out
}

func tabs(info core.SessionInfo) []protocol.TabTopology {
	out := make([]protocol.TabTopology, 0, len(info.Tabs))
	for _, t := range info.Tabs {
		out = append(out, protocol.TabTopology{
			TabID:      protocol.TabID(t.ID),
			Root:       topologyNode(t.Root),
			ActivePane: protocol.PaneID(t.ActivePane),
		})
	}
	return out
}

// attached builds the ATTACHED payload with every tab and the active tab.
func attached(info core.SessionInfo) *protocol.Attached {
	return &protocol.Attached{
		SessionID: protocol.SessionID(info.ID),
		Tabs:      tabs(info),
		ActiveTab: protocol.TabID(info.ActiveTab),
		PaneIDs:   paneIDs(info),
	}
}

func topology(info core.SessionInfo) protocol.Topology {
	return protocol.Topology{
		SessionID: protocol.SessionID(info.ID),
		Tabs:      tabs(info),
		ActiveTab: protocol.TabID(info.ActiveTab),
	}
}
