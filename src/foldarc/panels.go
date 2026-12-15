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
	// Leave both side switches fixed. A single flexible field absorbs the
	// remaining space after the command group and compression options.
	// 345 through View, 10 for the spacer, 60 for the separator,
	// preview and right inset, 24 between fields and 44 for the icon.
	reserved := 345 + 10 + 60 + 24 + 44 + 7
	// Editing replaces the inactive cut slot with New, compact on small windows.
	if width >= 1050 {
		reserved += 51
	} else {
		reserved += 15
	}
	if width >= 1120 {
		reserved += 35 // Rename next to Copy, when the editor has room.
	}
	if width < 960 {
		reserved -= 35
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
