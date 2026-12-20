package main

import (
	"path"
	"slices"
	"strings"
)

// clear retains the backing tables. After a bulk selection that would
// make every later single click clear a directory-sized allocation.
func (a *app) resetSelection() {
	if len(a.selection) > 1024 {
		a.selection = make(map[int]bool)
	} else {
		clear(a.selection)
	}
}

// Selection keys are stable archive entry IDs. Ranges use the current sorted,
// filtered order and may span more than one rendered page.
func (a *app) selectEntries(c command) {
	if !a.v.listing() || a.b == nil {
		return
	}
	if c.Op == "focusParent" && (!a.v.CanUp || a.v.Offset != 0) {
		return
	}
	if a.v.Collection {
		a.selectLocations(c)
		return
	}
	// The parent can take focus but must never enter the file selection.
	a.v.ParentFocus = c.Op == "focusParent"
	defer a.refreshPreview()
	if a.selection == nil {
		a.selection = make(map[int]bool)
	}
	toggle := func(id int) {
		if a.selection[id] {
			delete(a.selection, id)
		} else {
			a.selection[id] = true
		}
	}
	switch c.Op {
	case "none", "focusParent":
		a.v.LocationPicked = 0
		a.resetSelection()
		a.anchor = -1
	case "all", "invert":
		if len(a.selection) == 0 && len(a.order) > pageSize {
			a.selection = make(map[int]bool, len(a.order))
		}
		if c.Op == "invert" && len(a.selection) == len(a.b.items) && len(a.order) == len(a.selection) {
			a.resetSelection()
			break
		}
		for _, id := range a.order {
			if c.Op == "invert" {
				toggle(id)
			} else {
				a.selection[id] = true
			}
		}
	case "select":
		if c.Index < 0 || c.Index >= len(a.b.items) {
			return
		}
		switch c.Mode {
		case "toggle":
			toggle(c.Index)
		case "range", "addRange":
			lo, hi := slices.Index(a.order, a.anchor), slices.Index(a.order, c.Index)
			if hi < 0 {
				return
			}
			if lo < 0 {
				lo = hi
				a.anchor = c.Index
			}
			if c.Mode == "range" {
				if n := max(lo, hi) - min(lo, hi) + 1; n > 1024 && len(a.selection) < n/2 {
					a.selection = make(map[int]bool, n)
				} else {
					a.resetSelection()
				}
			}
			for _, id := range a.order[min(lo, hi) : max(lo, hi)+1] {
				a.selection[id] = true
			}
			a.updateSelection()
			return
		default:
			a.resetSelection()
			a.selection[c.Index] = true
		}
		a.anchor = c.Index
	case "marquee":
		// The browser only renders one window of a long list. Use positions
		// in the sorted view so auto-scroll can also select off-screen rows.
		if c.Index < 0 || c.End < c.Index || c.End > len(a.order) {
			return
		}
		if c.Mode != "toggle" && c.Mode != "add" {
			a.resetSelection()
			a.anchor = -1
		}
		if c.End > c.Index {
			a.anchor = a.order[c.Index]
		}
		lead := 0
		if a.cfg.Table.Mode >= 2 {
			lead = a.v.leadingSlots()
		}
		for k, id := range a.order[c.Index:c.End] {
			if c.Request > 1 && c.Request <= 12 && len(c.IDs) == 2 {
				column := (c.Index + k + lead) % c.Request
				if column < c.IDs[0] || column >= c.IDs[1] {
					continue
				}
			}
			if c.Mode == "toggle" {
				toggle(id)
			} else {
				a.selection[id] = true
			}
		}
	case "batch":
		if c.Mode != "toggle" && c.Mode != "add" {
			a.resetSelection()
		}
		seen := make(map[int]bool)
		for _, id := range c.IDs {
			if id < 0 || id >= len(a.b.items) || seen[id] {
				continue
			}
			seen[id] = true
			if c.Mode == "toggle" {
				toggle(id)
			} else {
				a.selection[id] = true
			}
			a.anchor = id
		}
	}
	a.updateSelection()
}

func (a *app) selectedIDs() map[int]bool {
	if len(a.selection) == 0 {
		return nil
	}
	if a.b.tree != nil {
		ids := make(map[int]bool, len(a.selection))
		stack := make([]int, 0, len(a.selection))
		for id := range a.selection {
			stack = append(stack, id)
		}
		for len(stack) > 0 {
			k := len(stack) - 1
			id := stack[k]
			stack = stack[:k]
			if ids[id] {
				continue
			}
			ids[id] = true
			if d := a.b.tree.dirs[id]; d != nil {
				stack = append(stack, d.children...)
			}
		}
		for i := range ids {
			if i >= a.b.tree.raw {
				delete(ids, i)
			}
		}
		return ids
	}
	ids := make(map[int]bool, len(a.selection))
	dirs := map[string]bool{}
	for id := range a.selection {
		ids[id] = true
		if e := a.b.items[id]; e.dir {
			dirs[path.Clean(e.name)] = true
		}
	}
	if len(dirs) > 0 {
		for i, e := range a.b.items {
			for parent := path.Dir(e.name); parent != "." && parent != "/"; parent = path.Dir(parent) {
				if dirs[parent] {
					ids[i] = true
					break
				}
			}
		}
	}
	return ids
}

func fileIcon(r row) string {
	switch strings.ToLower(r.Type) {
	case "目录":
		return "dir"
	case "exe", "dll", "msi", "app", "com", "so", "dylib":
		return "app"
	case "docx", "mdx", "txt", "md", "rtf", "doc", "pdf", "log", "ini", "json", "js", "go", "ts", "html", "css", "xml", "toml", "yml", "py":
		return "text"
	case "csv", "tsv", "xlsx", "xls", "ods":
		return "sheet"
	case "ppt", "pptx", "odp":
		return "slide"
	case "mp4", "mkv", "m4v", "mov", "avi", "mp3", "wav", "flac", "ogg":
		return "play"
	}
	if mediaTypes[strings.ToLower(r.Type)] != "" {
		return "play"
	}
	if picture(r.Name) || strings.EqualFold(r.Type, "svg") {
		return "image"
	}
	if formatOf(r.Name) != "" {
		return "archive"
	}
	return "file"
}
