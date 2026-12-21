package main

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"
)

// The only serialized data are public browser coordinates. Native handles,
// temporary books and namespace tokens for the system root never cross.
const maxTabUnits = 1 << 20

type tabPage struct {
	QuickLook bool     `json:"quickLook,omitempty"`
	Kind      string   `json:"kind"`
	Path      string   `json:"path"`
	Selected  []string `json:"selected"`
	Anchor    string   `json:"anchor"`
	Top       int      `json:"top"`
	Scroll    float64  `json:"scroll"`
	Query     string   `json:"query"`
	Sort      string   `json:"sort"`
	Desc      bool     `json:"desc"`
}
type tabState struct {
	Version int       `json:"version"`
	Current tabPage   `json:"current"`
	Back    []tabPage `json:"back"`
	Forward []tabPage `json:"forward"`
}

func (d *tabPage) UnmarshalJSON(b []byte) error {
	// Reject missing and null fields rather than accepting Go zero values.
	var required struct {
		Kind, Path, Anchor, Query, Sort *string
		Selected                        []string
		Top                             *int
		Scroll                          *float64
		Desc                            *bool
		QuickLook                       bool
	}
	if err := json.Unmarshal(b, &required); err != nil {
		return err
	}
	if required.Kind == nil || required.Path == nil || required.Anchor == nil || required.Query == nil || required.Sort == nil || required.Selected == nil || required.Top == nil || required.Scroll == nil || required.Desc == nil {
		return os.ErrInvalid
	}
	*d = tabPage{QuickLook: required.QuickLook, Kind: *required.Kind, Path: *required.Path, Anchor: *required.Anchor, Query: *required.Query, Sort: *required.Sort, Selected: required.Selected, Top: *required.Top, Scroll: *required.Scroll, Desc: *required.Desc}
	return nil
}

func (d tabPage) location() (location, bool) {
	if d.Top < 0 || d.Top > math.MaxInt32 || d.Scroll < 0 || d.Scroll > math.MaxFloat32 || math.IsNaN(d.Scroll) || strings.ContainsRune(d.Query, 0) || d.Selected == nil {
		return location{}, false
	}
	p := location{screen: "list", local: true, file: d.Path, top: d.Top, scroll: d.Scroll, query: d.Query, sort: d.Sort, descending: d.Desc}
	switch d.Sort {
	case "name", "size", "type":
	case "":
		p.sort = "name"
	case "modified", "date":
		p.sort = "date"
	default:
		return location{}, false
	}
	switch d.Kind {
	case "root":
		if d.Path != "" {
			return location{}, false
		}
		p.file = systemRoot().address
	case "folder":
		path := filepath.FromSlash(d.Path)
		if !filepath.IsAbs(path) || runtime.GOOS == "windows" && strings.Contains(path[len(filepath.VolumeName(path)):], ":") || strings.ContainsAny(path, "\x00\r\n") || strings.HasPrefix(path, `\\.\`) || strings.HasPrefix(path, `\\?\`) {
			return location{}, false
		}
		p.file = filepath.Clean(path)
	default:
		return location{}, false
	}
	names := make(map[string]bool, len(d.Selected))
	for _, key := range d.Selected {
		if key == "" || strings.ContainsRune(key, 0) || names[key] || d.Kind == "folder" && (key == "." || key == ".." || strings.Contains(key, "/") || runtime.GOOS == "windows" && strings.ContainsAny(key, "\\:")) {
			return location{}, false
		}
		names[key] = true
	}
	if d.Anchor != "" && !names[d.Anchor] {
		return location{}, false
	}
	if d.Kind == "root" {
		p.places = locationSelection{paths: names, focus: d.Anchor, anchor: d.Anchor}
	} else {
		p.selected, p.anchor = names, d.Anchor
	}
	return p, true
}
func exportPage(p location) (tabPage, bool) {
	if !p.local || p.screen != "list" || p.folderID != 0 || p.draft != nil || p.settings != 0 || len(p.members) > 0 {
		return tabPage{}, false
	}
	d := tabPage{Kind: "folder", Path: p.file, Selected: []string{}, Anchor: p.anchor, Top: p.top, Scroll: p.scroll, Query: p.query, Sort: p.sort, Desc: p.descending}
	names := p.selected
	if describeLocation(p.file).collection() {
		d.Kind, d.Path, d.Anchor, names = "root", "", p.places.focus, p.places.paths
	}
	switch p.sort {
	case "":
		d.Sort = "name"
	case "date":
		d.Sort = "modified"
	}
	for name, on := range names {
		if on {
			d.Selected = append(d.Selected, name)
		}
	}
	if d.Anchor != "" && !names[d.Anchor] {
		d.Selected = append(d.Selected, d.Anchor)
	}
	slices.Sort(d.Selected)
	_, ok := d.location()
	return d, ok
}
func encodeTab(t managerTab) string {
	current, ok := exportPage(t.at)
	if !ok {
		return ""
	}
	stack := func(entries []location) []tabPage {
		out := []tabPage{}
		for _, p := range entries {
			if d, ok := exportPage(p); ok {
				out = append(out, d)
			}
		}
		return out
	}
	current.QuickLook = t.quickLook
	state := tabState{2, current, stack(t.past), stack(t.future)}
	if len(state.Back) > 128 || len(state.Forward) > 128 {
		return ""
	}
	data, err := json.Marshal(state)
	if err != nil || len(data) > 4*maxTabUnits {
		return ""
	}
	return string(data)
}
func decodeTab(data string) (managerTab, bool) {
	var s tabState
	if !utf8.ValidString(data) || json.Unmarshal([]byte(data), &s) != nil || s.Version != 2 || s.Back == nil || s.Forward == nil || len(s.Back) > 128 || len(s.Forward) > 128 {
		return managerTab{}, false
	}
	at, ok := s.Current.location()
	if !ok {
		return managerTab{}, false
	}
	t := managerTab{quickLook: s.Current.QuickLook, at: at, position: len(s.Back)}
	for i, stack := range [][]tabPage{s.Back, s.Forward} {
		for _, d := range stack {
			p, ok := d.location()
			if !ok {
				return managerTab{}, false
			}
			if i == 0 {
				t.past = append(t.past, p)
			} else {
				t.future = append(t.future, p)
			}
		}
	}
	return t, true
}
func (a *app) importTabState(t managerTab) bool {
	if a.b == nil || !a.b.local || a.b.shelf != nil || fileKey(a.b.file) != fileKey(t.at.file) || !a.managerVisible() {
		return false
	}
	a.panes.init()
	a.panes.active.quickLook = t.quickLook
	a.restoreRows(t.at, nil)
	h := &a.history
	h.manager, h.past, h.future, h.position = t.at, t.past, t.future, t.position
	a.historyFlags()
	a.revision++
	return true
}
