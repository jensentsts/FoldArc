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

// All file surfaces share one toolbar grid in logical pixels. Keep the
// search field on the preview divider until the left cluster needs space,
// then compact labels and secondary actions before shrinking the input.
type toolbarMetrics struct {
	Search, Password, Format, Level, Volume int
	SaveLabel                               bool
}

func toolbarSize(width, preview, language int) toolbarMetrics {
	if preview == 0 || preview == width {
		preview = 300
	}
	b := toolbarMetrics{Search: max(165, min(preview-11, width/2)), Volume: 110, Format: 104, Level: 108, SaveLabel: width >= 1000}
	// Only the creation row participates here. The tree and preview live
	// entirely in the path bar, whose width depends on the preview panel.
	const tool = 30 + 5
	const divider = 1 + 2*4 + 5
	const view = 47 + 5
	const saveIcon = 44
	const gaps = 10 + 4*6 + 7
	reserved := 2*11 + 4*tool + 2*divider + view + saveIcon + gaps // Add, Paste, Copy, Remove
	if width >= 1050 {
		reserved += 86 + 5
	} else {
		reserved += 50 + 5
	}
	if width >= 1120 {
		reserved += tool + 44 // Rename and the optional station action.
	}
	if width >= 960 {
		reserved += tool // Invert selection
	}
	if width < 1070 {
		b.Volume, b.Format, b.Level = 94, 82, 94
	}
	if language != 0 {
		b.SaveLabel = width >= 1120
		if language == 1 {
			b.Level = 108
		}
	}
	if b.SaveLabel {
		reserved += 60
	}
	b.Password = min(600, max(140, width-reserved-b.Volume-b.Format-b.Level))
	return b
}
