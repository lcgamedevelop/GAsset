package desktop

import (
	"slices"
	"strconv"
)

const (
	paneLimit         = 4
	paneMinimumWidth  = 144
	paneMinimumHeight = 132
	paneDividerWidth  = 1
	defaultPaneRatio  = 0.5
)

type paneSplitDirection string

const (
	paneSplitRight paneSplitDirection = "right"
	paneSplitDown  paneSplitDirection = "down"
)

type paneLayout struct {
	root   *paneLayoutNode
	nextID uint64
}

type paneLayoutNode struct {
	id        string
	direction paneSplitDirection
	first     *paneLayoutNode
	second    *paneLayoutNode
	ratio     float32
}

func newPaneLayout() *paneLayout {
	layout := &paneLayout{}
	layout.root = layout.newPane()
	return layout
}

func (layout *paneLayout) newPane() *paneLayoutNode {
	layout.nextID++
	return &paneLayoutNode{id: "pane-" + strconv.FormatUint(layout.nextID, 10)}
}

func (layout *paneLayout) paneIDs() []string {
	return layout.root.appendPaneIDs(nil)
}

func (node *paneLayoutNode) leaf() bool {
	return node.first == nil
}

func (node *paneLayoutNode) appendPaneIDs(ids []string) []string {
	if node.leaf() {
		return append(ids, node.id)
	}
	return node.second.appendPaneIDs(node.first.appendPaneIDs(ids))
}

func (layout *paneLayout) split(id string, direction paneSplitDirection) (string, bool) {
	ids := layout.paneIDs()
	if len(ids) >= paneLimit || !slices.Contains(ids, id) ||
		(direction != paneSplitRight && direction != paneSplitDown) {
		return "", false
	}
	second := layout.newPane()
	layout.root = layout.root.insertSplit(id, second, direction)
	return second.id, true
}

func (node *paneLayoutNode) insertSplit(id string, second *paneLayoutNode, direction paneSplitDirection) *paneLayoutNode {
	if node.leaf() {
		if node.id != id {
			return node
		}
		return &paneLayoutNode{
			id:        "split-" + second.id,
			direction: direction,
			first:     node,
			second:    second,
			ratio:     defaultPaneRatio,
		}
	}
	node.first = node.first.insertSplit(id, second, direction)
	node.second = node.second.insertSplit(id, second, direction)
	return node
}

// close keeps the nearest sibling subtree and returns the leaf at its shared
// edge for focus. When several leaves share the edge, pick the first in order.
func (layout *paneLayout) close(id string) (string, bool) {
	if layout.root.leaf() {
		return "", false
	}
	var focus string
	layout.root, focus = layout.root.remove(id)
	return focus, focus != ""
}

func (node *paneLayoutNode) remove(id string) (*paneLayoutNode, string) {
	if node.leaf() {
		if node.id == id {
			return nil, ""
		}
		return node, ""
	}
	first, focus := node.first.remove(id)
	if first == nil {
		return node.second, node.second.edgePane(node.direction, false)
	}
	if focus != "" {
		node.first = first
		return node, focus
	}
	second, focus := node.second.remove(id)
	if second == nil {
		return node.first, node.first.edgePane(node.direction, true)
	}
	node.second = second
	return node, focus
}

func (node *paneLayoutNode) edgePane(direction paneSplitDirection, trailing bool) string {
	for !node.leaf() {
		if trailing && node.direction == direction {
			node = node.second
		} else {
			node = node.first
		}
	}
	return node.id
}

func (layout *paneLayout) keepOnly(id string) ([]string, bool) {
	ids := layout.paneIDs()
	index := slices.Index(ids, id)
	if index < 0 || len(ids) < 2 {
		return nil, false
	}
	layout.root = layout.root.findPane(id)
	return slices.Delete(ids, index, index+1), true
}

func (node *paneLayoutNode) findPane(id string) *paneLayoutNode {
	if node.leaf() {
		if node.id == id {
			return node
		}
		return nil
	}
	if first := node.first.findPane(id); first != nil {
		return first
	}
	return node.second.findPane(id)
}

func (node *paneLayoutNode) minimum() (width, height float32) {
	if node.leaf() {
		return paneMinimumWidth, paneMinimumHeight
	}
	firstWidth, firstHeight := node.first.minimum()
	secondWidth, secondHeight := node.second.minimum()
	if node.direction == paneSplitDown {
		return max(firstWidth, secondWidth), firstHeight + paneDividerWidth + secondHeight
	}
	return firstWidth + paneDividerWidth + secondWidth, max(firstHeight, secondHeight)
}

func (node *paneLayoutNode) axisMinimums() (first, second float32) {
	firstWidth, firstHeight := node.first.minimum()
	secondWidth, secondHeight := node.second.minimum()
	if node.direction == paneSplitDown {
		return firstHeight, secondHeight
	}
	return firstWidth, secondWidth
}

// lengths returns the available dimensions along the split axis. If the
// viewport is smaller than the subtree minima, both sides give up space
// in proportion to their minima without changing the preferred ratio.
func (node *paneLayoutNode) lengths(total float32) (first, divider, second float32) {
	if node.leaf() {
		return max(0, total), 0, 0
	}
	divider = min(paneDividerWidth, max(0, total))
	available := max(0, total-divider)
	firstMin, secondMin := node.axisMinimums()
	if available < firstMin+secondMin {
		first = available * firstMin / (firstMin + secondMin)
	} else {
		first = min(max(available*node.ratio, firstMin), available-secondMin)
	}
	return first, divider, available - first
}

// resize sets a split's preferred ratio from a dragged divider position.
func (node *paneLayoutNode) resize(total, first float32) bool {
	if node.leaf() {
		return false
	}
	available := total - paneDividerWidth
	firstMin, secondMin := node.axisMinimums()
	if available <= firstMin+secondMin {
		return false
	}
	ratio := min(max(first, firstMin), available-secondMin) / available
	if ratio == node.ratio {
		return false
	}
	node.ratio = ratio
	return true
}
