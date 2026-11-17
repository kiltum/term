package core

// node is a node in a tab's binary split tree. A leaf has pane set and no
// children; an internal node has a nonzero id, an orientation, a ratio and two
// children. Leaf nodes have no NodeID because only splits can be addressed by
// SetRatio.
type node struct {
	id     NodeID
	orient Orientation
	ratio  float64
	first  *node
	second *node
	pane   *pane
}

func (n *node) leaf() bool { return n.pane != nil }

// walk visits the node and its descendants in layout order.
func (n *node) walk(fn func(*node)) {
	if n == nil {
		return
	}
	fn(n)
	if !n.leaf() {
		n.first.walk(fn)
		n.second.walk(fn)
	}
}

// tab holds one split tree and its active pane.
type tab struct {
	id         TabID
	session    *session
	root       *node
	activePane PaneID
}

func (t *tab) walk(fn func(*node)) {
	if t == nil {
		return
	}
	t.root.walk(fn)
}

// firstPanePreferLive returns the first live pane in layout order, falling
// back to the first pane when every pane is unhealthy. It returns zero only
// for an empty tree.
func (t *tab) firstPanePreferLive() PaneID {
	var first, live PaneID
	t.walk(func(n *node) {
		if n.pane == nil {
			return
		}
		if first == 0 {
			first = n.pane.id
		}
		if live == 0 && n.pane.state.Live() {
			live = n.pane.id
		}
	})
	if live != 0 {
		return live
	}
	return first
}

// findParent returns the parent of target, or nil when target is the root or
// is not in the tree.
func findParent(root, target *node) *node {
	if root == nil || root.leaf() {
		return nil
	}
	if root.first == target || root.second == target {
		return root
	}
	if parent := findParent(root.first, target); parent != nil {
		return parent
	}
	return findParent(root.second, target)
}

// replaceNode swaps old for replacement somewhere in the tree.
func replaceNode(t *tab, old, replacement *node) bool {
	if t.root == old {
		t.root = replacement
		return true
	}
	parent := findParent(t.root, old)
	if parent == nil {
		return false
	}
	switch {
	case parent.first == old:
		parent.first = replacement
	case parent.second == old:
		parent.second = replacement
	default:
		return false
	}
	return true
}

// removeLeaf removes a leaf and returns the internal parent that became
// redundant, which the caller removes from the node index. It returns nil when
// the tree has a single leaf (the caller handles that case) or when the leaf is
// not in the tree.
func (t *tab) removeLeaf(leaf *node) *node {
	if t.root == nil || t.root == leaf {
		return nil
	}
	parent := findParent(t.root, leaf)
	if parent == nil {
		return nil
	}
	sibling := parent.first
	if sibling == leaf {
		sibling = parent.second
	}
	if !replaceNode(t, parent, sibling) {
		return nil
	}
	return parent
}

// layoutOf snapshots a tree into a value Layout. Each child is a copy, so
// callers cannot mutate workspace state through a snapshot.
func layoutOf(n *node) Layout {
	if n == nil {
		return Layout{}
	}
	if n.leaf() {
		return Layout{Pane: n.pane.id}
	}
	first := layoutOf(n.first)
	second := layoutOf(n.second)
	return Layout{
		Node:        n.id,
		Orientation: n.orient,
		Ratio:       n.ratio,
		First:       &first,
		Second:      &second,
	}
}
