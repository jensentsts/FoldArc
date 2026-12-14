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
	Search, Password, Format, Level, Volume, Style                int
	FolderLabel, BrowseLabel, WideHint, Copy, Invert, VolumeLabel bool
}

func toolbarSize(width, preview, language int) toolbarMetrics {
	if preview == 0 || preview == width {
		preview = 300
	}
	// At minimum width the left side still fits a custom multi-part ZIP.
	search := max(165, min(preview-11, width/2, width-545))
	left := width - 11 - search
	b := toolbarMetrics{Search: search, Format: 118, Level: 122, Volume: 122, Style: 124}
	if width < 980 {
		b.Format, b.Level = 98, 104
	}
	// Reserve the password hint's full footprint even when it is hidden.
	// Longer Japanese and English labels collapse to icon buttons earlier.
	extra, reserve := 0, 677
	switch language {
	case 1:
		extra = 36
	case 2:
		extra, reserve = 176, 717
	}
	b.FolderLabel = width >= 1032+extra
	b.BrowseLabel = width >= 1120+extra
	b.WideHint = width >= 1220+extra
	b.Password = max(140, min(360, width*26/100, width-reserve))
	b.Copy = left >= 606
	b.Invert = left >= 650
	b.VolumeLabel = left >= 730+extra
	if left < 730 {
		b.Volume, b.Style = 104, 118
	}
	if left < 606 {
		b.Volume, b.Style = 96, 110
	}
	return b
}
