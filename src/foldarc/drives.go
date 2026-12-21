package main

import (
	"context"
	"fmt"
	"strings"
)

// Name is a filesystem root or the canonical Windows parsing name. Only
// physical roots enter the filesystem catalog. Selection uses display IDs.
// Virtual entries can be opened explicitly but cannot accept file writes.
type locationTile struct {
	ID                           int
	Name, Title, Info            string
	Caption, Volume              string
	Thumb                        string `json:",omitempty"`
	Used                         float64
	Low, Virtual, Device, Picked bool
	Hits                         labelSpans
	kind, label, fs              string
	free, total                  int64
}

// An external provider can have a path-looking identifier. Its advertised
// target kind, never the spelling of its identifier, decides whether IO is safe.
func (d locationTile) target() browserLocation {
	if d.Virtual {
		return browserLocation{kind: shellTarget, address: d.Name, collectionTitle: d.Title}
	}
	return describeLocation(d.Name)
}

func scanDrives(ctx context.Context) []locationTile {
	roots := diskRoots()
	drives := make([]locationTile, 0, len(roots))
	for i, root := range roots {
		if ctx.Err() != nil {
			break
		}
		drives = append(drives, driveInfo(i, root))
	}
	return drives
}

func (a *app) displayDrives(drives []locationTile) []locationTile {
	out := make([]locationTile, 0, len(drives))
	var query *searchPlan
	if a.query != "" && !a.nav.resultsInPane {
		query = compileSearch(a.query)
	}

	for _, d := range drives {
		if d.target().filesystem() {
			d.Title = a.driveTitle(d)
		} else {
			d.Info = a.translate(d.kind)
		}
		d.Caption, d.Hits = d.Title, ""
		if query != nil {
			row := locationEntry{name: d.Title, details: a.translate(d.kind), directory: true, size: -1}
			if d.target().filesystem() {
				row.displayPath = strings.ReplaceAll(d.Name, "\\", "/")
				row.details = row.displayPath + " " + d.fs + " " + row.details
			}
			hits, ok := row.matchName(query)
			if !ok {
				continue
			}
			d.Hits = hits
		}
		if suffix := volumeSuffix(d.Name); d.target().filesystem() && suffix != "" {
			d.Volume = suffix
			d.Caption = strings.TrimSuffix(d.Title, " "+d.Volume)
			if d.Hits != "" {
				d.Hits = query.marks(d.Caption, false)
			}
		}
		d.ID = len(out)
		if d.total > 0 {
			d.free = min(d.total, max(0, d.free))
			d.Used = float64(d.total-d.free) / float64(d.total)
			d.Low = d.free <= d.total/10
			d.Info = fmt.Sprintf(a.translate("%s 可用，共 %s"), driveSize(d.free), driveSize(d.total))
		}
		out = append(out, d)
	}
	return out
}

// Compact labels in tiles, precise values in the inspector.
func driveSize(n int64) string {
	s := size(n)
	if number, unit, ok := strings.Cut(s, " "); ok && strings.Contains(number, ".") {
		return strings.TrimRight(strings.TrimRight(number, "0"), ".") + " " + unit
	}
	return s
}

func (v *view) pickedVolume() string {
	if v.Collection && v.LocationPicked > 0 && v.LocationPicked <= len(v.Locations) {
		return v.Locations[v.LocationPicked-1].Name
	}
	return ""
}

// Preserve identity, not the numeric tile position, when a device arrives,
// is unplugged, or a search filter changes the visible ordering.
type locationSelection struct {
	paths         map[string]bool
	focus, anchor string
}

func (v *view) rememberLocations() locationSelection {
	var saved locationSelection
	if !v.Collection || v.LocationCount == 0 {
		return saved
	}
	saved.paths = make(map[string]bool, v.LocationCount)
	for i, d := range v.Locations {
		if d.Picked {
			saved.paths[d.Name] = true
		}
		if v.LocationPicked == i+1 {
			saved.focus = d.Name
		}
		if v.driveAnchor == i+1 {
			saved.anchor = d.Name
		}
	}
	return saved
}
func (v *view) restoreLocations(saved locationSelection) {
	v.LocationPicked, v.LocationCount, v.driveAnchor = 0, 0, 0
	for i := range v.Locations {
		d := &v.Locations[i]
		d.Picked = saved.paths[d.Name]
		if !d.Picked {
			continue
		}
		v.LocationCount++
		if v.LocationPicked == 0 || saved.focus == d.Name {
			v.LocationPicked = i + 1
		}
		if saved.anchor == d.Name {
			v.driveAnchor = i + 1
		}
	}
	if v.driveAnchor == 0 {
		v.driveAnchor = v.LocationPicked
	}
}

func (v *view) selectVolume(root string) {
	v.LocationPicked, v.LocationCount, v.driveAnchor = 0, 0, 0
	for i := range v.Locations {
		v.Locations[i].Picked = false
	}
	if root != "" {
		for i, d := range v.Locations {
			if strings.EqualFold(root, d.Name) {
				v.LocationPicked, v.LocationCount, v.driveAnchor = i+1, 1, i+1
				v.Locations[i].Picked = true
				break
			}
		}
	}
}

func (a *app) describeDrives(p *preview) {
	v := &a.v
	if v.LocationCount > 1 {
		p.Title = fmt.Sprintf("已选 %d 项", v.LocationCount)
		p.Info = "批量选择"
		for _, d := range v.Locations {
			if d.Picked {
				p.pair(d.Title, a.translate(d.kind))
			}
		}
		return
	}
	if v.pickedVolume() == "" {
		p.Info = v.locationSummary()
		for _, d := range v.Locations {
			desc := a.translate(d.kind)
			if d.total > 0 {
				desc = fmt.Sprintf(a.translate("%s 可用"), driveSize(d.free))
			}
			if d.Virtual || a.locationNames[d.Name] != "" {
				p.pair(d.Title, desc)
			} else {
				p.pair(d.Name, desc)
			}
		}
		return
	}
	d := v.Locations[v.LocationPicked-1]
	p.Title = d.Title
	p.Info = a.translate(d.kind)
	if d.Virtual {
		return
	}
	p.pair("位置", d.Name)
	if d.fs != "" {
		p.pair("文件系统", d.fs)
	}
	if d.total > 0 {
		p.pair("容量", size(d.total))
		p.pair("已用空间", size(d.total-d.free))
		p.pair("可用空间", size(d.free))
	}
	p.Note = "双击打开驱动器"
}

// The Windows renderer supplies read-only namespace discovery. Portable
// builds and catalog-only tests only expose the physical filesystem roots.
var openLocation = func(path string) error { return launch(path) }

func (v *view) locationSummary() string {
	for _, d := range v.Locations {
		if d.Virtual {
			return fmt.Sprintf("当前 %d 项", len(v.Locations))
		}
	}
	return fmt.Sprintf("%d 个驱动器", len(v.Locations))
}
func (v *view) locationSet() map[int]bool {
	out := map[int]bool{}
	for i, d := range v.Locations {
		if d.Picked {
			out[i] = true
		}
	}
	return out
}
func (v *view) locationPaths() string {
	var paths []string
	for _, d := range v.Locations {
		if d.Picked {
			paths = append(paths, d.Name)
		}
	}
	if len(paths) == 0 {
		return v.pickedVolume()
	}
	return strings.Join(paths, "\r\n")
}
func (a *app) markLocations(set map[int]bool, current int) {
	v := &a.v
	v.LocationCount, v.LocationPicked = 0, 0
	for i := range v.Locations {
		on := set[i]
		v.Locations[i].Picked = on
		if on {
			v.LocationCount++
			if v.LocationPicked == 0 || current == i {
				v.LocationPicked = i + 1
			}
		}
	}
	a.selectionSummary()
	a.refreshPreview()
}
func (a *app) selectLocations(c command) {
	v := &a.v
	i := c.Index
	set := v.locationSet()
	switch c.Op {
	case "none":
		clear(set)
		v.driveAnchor = 0
	case "all", "invert":
		for j := range v.Locations {
			set[j] = c.Op == "all" || !set[j]
		}
	case "pickLocation":
		if i < 0 || i >= len(v.Locations) {
			clear(set)
			v.driveAnchor = 0
			break
		}
		switch c.Mode {
		case "range", "addRange":
			anchor := v.driveAnchor - 1
			if anchor < 0 || anchor >= len(v.Locations) {
				anchor = i
				v.driveAnchor = i + 1
			}
			if c.Mode == "range" {
				clear(set)
			}
			for j := min(anchor, i); j <= max(anchor, i); j++ {
				set[j] = true
			}
		case "toggle":
			set[i] = !set[i]
			v.driveAnchor = i + 1
		default:
			clear(set)
			set[i] = true
			v.driveAnchor = i + 1
		}
	default:
		return
	}
	a.markLocations(set, i)
}
