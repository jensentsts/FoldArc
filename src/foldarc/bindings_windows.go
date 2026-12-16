//go:build !portable

package main

import "slices"

// Each repeated region subscribes only to its viewport. A cursor move,
// progress update or preview completion must not rebuild every other loop.
// Take a value snapshot: the model deliberately reuses its backing slices.
type regionSink struct {
	set   func(string, any)
	patch func(string, any) bool
}

type repeatedRegion[T comparable] struct {
	previous []T
}

func (r *repeatedRegion[T]) publish(name string, rows []T, sink regionSink) bool {
	if slices.Equal(r.previous, rows) {
		return false
	}
	if len(rows) == 0 {
		r.previous = nil
		sink.set(name, []T{})
		return true
	}
	// Null means "reuse this slot" only on the extended native call.
	// Missing extension or rejected delta always sends a full snapshot.
	sent := false
	if sink.patch != nil && len(r.previous) > 0 {
		var patch []*T
		for i := range rows {
			if i < len(r.previous) && rows[i] == r.previous[i] {
				if patch == nil {
					patch = make([]*T, len(rows))
					for j := 0; j < i; j++ {
						patch[j] = &rows[j]
					}
				}
			} else if patch != nil {
				patch[i] = &rows[i]
			}
		}
		if patch != nil {
			sent = sink.patch(name, patch)
		}
	}
	if !sent {
		sink.set(name, rows)
	}
	if cap(r.previous) > 4*len(rows) {
		r.previous = nil
	} else if len(rows) < len(r.previous) {
		clear(r.previous[len(rows):])
	}
	r.previous = append(r.previous[:0], rows...)
	return true
}

// Native controls cost much more to create than they do to rebind.
// When a directory is smaller than the previous viewport, keep at most
// one page of keyed slots. Blank slots have no metadata, no visible
// widget and no entry in the model, hit testing, or the scroll extent.
type fileWindow struct {
	repeatedRegion[row]
	blank []row
}

func (w *fileWindow) project(rows []row, retain bool) []row {
	count := min(pageSize, len(w.previous))
	if !retain || len(rows) >= count {
		w.blank = nil
		return rows
	}
	if cap(w.blank) < count {
		w.blank = make([]row, count)
	}
	slots := w.blank[:count]
	copy(slots, rows)
	for i := len(rows); i < count; i++ {
		slots[i] = row{ID: -3 - i}
	}
	return slots
}
