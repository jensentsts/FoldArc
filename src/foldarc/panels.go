package main

const (
	minTree       = 148
	maxTree       = 420
	minPeek       = 242
	maxPeek       = 2560
	minGrid       = 320
	splitterWidth = 1
)

// Keep saved widths independent of temporary constraints, e.g. when snapping
// the window to one side of the screen.
func panelWidths(total int, cfg preferences, moving string) (tree, peek int) {
	space := total - minGrid
	if !cfg.HideTree {
		tree = cfg.TreeWidth
		if tree == 0 {
			tree = 212
		}
		space -= splitterWidth
	}
	if !cfg.HidePreview {
		peek = cfg.PreviewWidth
		if peek == 0 {
			peek = min(760, max(340, total*36/100))
		}
		space -= splitterWidth
	}
	if moving == "treeWidth" {
		tree = min(tree, max(minTree, space-peek))
	} else {
		peek = min(peek, max(minPeek, space-tree))
	}
	if tree+peek > space {
		tree = min(tree, max(minTree, space-peek))
		peek = min(peek, max(minPeek, space-tree))
	}
	return tree, peek
}
