package desktop

import (
	"math"
	"slices"
	"testing"
)

func TestPaneLayoutSplitTopology(t *testing.T) {
	layout := newPaneLayout()
	original := layout.root
	right := splitPaneForTest(t, layout, original.id, paneSplitRight)
	wantPaneMinimum(t, layout.root, 289, 132)
	wantPaneLengths(t, layout.root, 801, 400, 1, 400)
	wantPaneIDs(t, layout, original.id, right)
	if layout.root.first != original || layout.root.direction != paneSplitRight || layout.root.ratio != 0.5 {
		t.Fatal("the right split changed the existing slot or its initial geometry")
	}

	leftBottom := splitPaneForTest(t, layout, original.id, paneSplitDown)
	wantPaneMinimum(t, layout.root, 289, 265)
	wantPaneIDs(t, layout, original.id, leftBottom, right)
	root, left := layout.root, layout.root.first

	rightBottom := splitPaneForTest(t, layout, right, paneSplitDown)
	wantPaneMinimum(t, layout.root, 289, 265)
	wantPaneIDs(t, layout, original.id, leftBottom, right, rightBottom)
	if layout.root != root || layout.root.first != left || left.first != original ||
		layout.root.second.direction != paneSplitDown || layout.root.second.second.id != rightBottom {
		t.Fatal("splitting the right pane changed the left subtree")
	}
	if _, ok := layout.split(original.id, paneSplitRight); ok {
		t.Fatal("the fifth pane was admitted")
	}
	if layout.nextID != 4 {
		t.Fatalf("rejected split allocated an identity: %d", layout.nextID)
	}
}

func TestPaneLayoutCloseAndKeepOnly(t *testing.T) {
	layout := newPaneLayout()
	original := layout.root
	right := splitPaneForTest(t, layout, original.id, paneSplitRight)
	middle := splitPaneForTest(t, layout, original.id, paneSplitRight)
	bottomRight := splitPaneForTest(t, layout, right, paneSplitDown)
	rightNode := layout.root.findPane(right)
	protect := layout.root.first

	if focus, ok := layout.close("unknown"); ok || focus != "" {
		t.Fatalf("closing unknown pane succeeded: %q", focus)
	}
	if focus, ok := layout.close(bottomRight); !ok || focus != right {
		t.Fatalf("closing %s focused %q instead of %s", bottomRight, focus, right)
	}
	if layout.root.first != protect || layout.root.second != rightNode {
		t.Fatal("close failed to retain the other branches")
	}
	if focus, ok := layout.close(right); !ok || focus != middle {
		t.Fatalf("closing right pane should pick the neighbor at its left boundary, got %q", focus)
	}
	wantPaneIDs(t, layout, original.id, middle)
	next := splitPaneForTest(t, layout, middle, paneSplitDown)
	if next != "pane-5" {
		t.Fatalf("closed pane identity was reused: %q", next)
	}

	if removed, ok := layout.keepOnly(original.id); !ok || !slices.Equal(removed, []string{middle, next}) {
		t.Fatalf("keep only removed %v", removed)
	}
	if layout.root != original {
		t.Fatal("keep only changed the preserved pane identity")
	}
	wantPaneIDs(t, layout, original.id)
	if _, ok := layout.close(original.id); ok {
		t.Fatal("closing the last pane succeeded")
	}
	if _, ok := layout.keepOnly(original.id); ok {
		t.Fatal("keep only succeeded with one pane")
	}
	if _, ok := layout.split(original.id, "diagonal"); ok {
		t.Fatal("diagonal split succeeded")
	}
}

func TestPaneLayoutVerticalNeighbors(t *testing.T) {
	layout := newPaneLayout()
	top := layout.root.id
	bottom := splitPaneForTest(t, layout, top, paneSplitDown)
	topRight := splitPaneForTest(t, layout, top, paneSplitRight)
	bottomBottom := splitPaneForTest(t, layout, bottom, paneSplitDown)
	if focus, ok := layout.close(topRight); !ok || focus != top {
		t.Fatalf("closing top-right should focus top-left, got %q", focus)
	}
	if focus, ok := layout.close(top); !ok || focus != bottom {
		t.Fatalf("closing top should focus the topmost survivor, got %q", focus)
	}
	wantPaneIDs(t, layout, bottom, bottomBottom)
	wantPaneMinimum(t, layout.root, 144, 265)
	wantPaneLengths(t, layout.root, 560, 279.5, 1, 279.5)
}

func TestPaneLayoutResizeAndMinimums(t *testing.T) {
	layout := newPaneLayout()
	original := layout.root.id
	right := splitPaneForTest(t, layout, original, paneSplitRight)
	middle := splitPaneForTest(t, layout, original, paneSplitRight)
	_ = splitPaneForTest(t, layout, right, paneSplitRight)
	wantPaneMinimum(t, layout.root, 579, 132)
	wantPaneIDs(t, layout, original, middle, right, "pane-4")

	root := layout.root
	wantPaneLengths(t, root, 799, 399, 1, 399)
	wantPaneLengths(t, root, 579, 289, 1, 289)
	wantPaneLengths(t, root, 400, 199.5, 1, 199.5)

	if !root.resize(799, 710) {
		t.Fatal("expected the dragged divider to use the trailing subtree minimum")
	}
	wantPaneLengths(t, root, 799, 509, 1, 289)
	wantedRatio := root.ratio
	if root.resize(579, 400) || root.ratio != wantedRatio {
		t.Fatal("drag at the summed minimum changed the saved ratio")
	}
	wantPaneLengths(t, root, 400, 199.5, 1, 199.5)
	wantPaneLengths(t, root, 799, 509, 1, 289)

	if !root.resize(799, 3) {
		t.Fatal("expected the dragged divider to use the leading subtree minimum")
	}
	wantPaneLengths(t, root, 799, 289, 1, 509)
	wantPaneLengths(t, root, 0, 0, 0, 0)

	vertical := newPaneLayout()
	top := vertical.root.id
	bottom := splitPaneForTest(t, vertical, top, paneSplitDown)
	_ = splitPaneForTest(t, vertical, bottom, paneSplitDown)
	wantPaneMinimum(t, vertical.root, 144, 398)
	wantPaneLengths(t, vertical.root, 475, 209, 1, 265)
	wantPaneLengths(t, vertical.root, 199.5, 66, 1, 132.5)
}

func splitPaneForTest(t *testing.T, layout *paneLayout, id string, direction paneSplitDirection) string {
	t.Helper()
	next, ok := layout.split(id, direction)
	if !ok {
		t.Fatalf("split %q %q failed", id, direction)
	}
	return next
}

func wantPaneIDs(t *testing.T, layout *paneLayout, want ...string) {
	t.Helper()
	if got := layout.paneIDs(); !slices.Equal(got, want) {
		t.Fatalf("pane order %v, want %v", got, want)
	}
}

func wantPaneMinimum(t *testing.T, node *paneLayoutNode, wantWidth, wantHeight float32) {
	t.Helper()
	if width, height := node.minimum(); width != wantWidth || height != wantHeight {
		t.Fatalf("minimum %.2f × %.2f, want %.2f × %.2f", width, height, wantWidth, wantHeight)
	}
}

func wantPaneLengths(t *testing.T, node *paneLayoutNode, total, wantFirst, wantDivider, wantSecond float32) {
	t.Helper()
	first, divider, second := node.lengths(total)
	if math.Abs(float64(first-wantFirst)) > 0.01 || divider != wantDivider ||
		math.Abs(float64(second-wantSecond)) > 0.01 {
		t.Fatalf("available %.2f: got (%.2f, %.2f, %.2f), want (%.2f, %.2f, %.2f)",
			total, first, divider, second, wantFirst, wantDivider, wantSecond)
	}
}
