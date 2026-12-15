package main

import "slices"

// Root order is independent of the active book's expanded rows. Never treat
// a child index, a drive, or a virtual parent entry as a workspace identity.
func (a *app) orderedRoots(roots []nodeView) []nodeView {
	if len(a.rootOrder) == 0 {
		return roots
	}
	pending := make(map[int]nodeView, len(roots))
	for _, r := range roots {
		pending[r.TabID] = r
	}
	result := make([]nodeView, 0, len(roots))
	for _, id := range a.rootOrder {
		if r, ok := pending[id]; ok {
			result = append(result, r)
			delete(pending, id)
		}
	}
	// A new group retains its directory-similarity order. Existing roots
	// never get moved merely because another archive has been opened.
	for _, r := range roots {
		if _, ok := pending[r.TabID]; ok {
			result = append(result, r)
		}
	}
	a.rootOrder = a.rootOrder[:0]
	for _, r := range result {
		a.rootOrder = append(a.rootOrder, r.TabID)
	}
	return result
}

func (a *app) moveRoot(id, target int, after bool) {
	if !a.v.listing() || a.v.Settings != 0 || id <= 0 || target <= 0 || id == target {
		return
	}
	var order []int
	for _, n := range a.v.Tree {
		if n.TabID > 0 {
			order = append(order, n.TabID)
		}
	}
	from, to := slices.Index(order, id), slices.Index(order, target)
	if from < 0 || to < 0 {
		return
	}
	if after {
		to++
	}
	if from < to {
		to--
	}
	if from == to {
		return
	}
	order = slices.Delete(order, from, from+1)
	order = slices.Insert(order, to, id)
	a.rootOrder = order
	// Keep 'close and activate neighbour' consistent with the visible order.
	rank := make(map[int]int, len(order))
	for i, key := range order {
		rank[key] = i
	}
	slices.SortStableFunc(a.tabs, func(x, y *archiveTab) int { return rank[x.id] - rank[y.id] })
	slices.SortStableFunc(a.folders, func(x, y *folderRoot) int { return rank[x.id] - rank[y.id] })
	// Only the relative order of the two persistent providers belongs in
	// preferences. User paths and drafts never enter the settings file.
	i, hasClip := rank[shelfBase+clipID]
	j, hasStation := rank[shelfBase+stationID]
	if hasClip && hasStation && a.cfg.StationFirst != (j < i) {
		p := a.cfg
		p.preservePlugins(0)
		p.StationFirst = j < i
		if err := savePreferences(p); err != nil {
			a.preferenceError(err.Error())
		} else {
			a.cfg = p
		}
	}
	a.treeRows()
}
