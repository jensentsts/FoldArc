package main

import (
	"strings"
	"time"
)

// Keep opaque shell or picker IDs outside the search plan. Only a visible
// path is searchable. The caller retains its native resource and lifetime.
type locationEntry struct {
	name, displayPath, details string
	directory                  bool
	size                       int64 // -1 if unknown
	modified                   time.Time
}

func (e locationEntry) matchName(q *searchPlan) (labelSpans, bool) {
	if e.name == "" || strings.ContainsRune(e.name, '\x00') || q.path && e.displayPath == "" || !q.matchesEntry(e.name, e.displayPath, e.details, e.directory, e.size, e.modified) {
		return "", false
	}
	return q.marks(e.name, false), true
}
