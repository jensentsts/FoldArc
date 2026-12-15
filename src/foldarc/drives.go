package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
)

// Name is always the filesystem root. A localized caption or a user volume
// label must never become a path or the identity of a history entry.
type driveView struct {
	ID                int
	Name, Title, Info string
	Caption, Volume   string
	Thumb             string `json:",omitempty"`
	Used              float64
	Low               bool
	kind, label, fs   string
	free, total       int64
}

func scanDrives(ctx context.Context) []driveView {
	roots := diskRoots()
	drives := make([]driveView, 0, len(roots))
	for i, root := range roots {
		if ctx.Err() != nil {
			break
		}
		drives = append(drives, driveInfo(i, root))
	}
	return drives
}

func (a *app) driveTitle(d driveView) string {
	vol := filepath.VolumeName(d.Name)
	if len(vol) != 2 || vol[1] != ':' {
		return d.Name
	}
	title := d.label
	if title == "" {
		title = a.translate(d.kind)
		if title == "" {
			title = a.translate("驱动器")
		}
	}
	return title + " (" + strings.ToUpper(vol) + ")"
}

func (a *app) displayDrives(drives []driveView) []driveView {
	out := make([]driveView, 0, len(drives))
	query := strings.ToLower(strings.TrimSpace(a.query))
	for _, d := range drives {
		d.Title = a.driveTitle(d)
		if query != "" && !strings.Contains(strings.ToLower(d.Title+" "+d.Name+" "+d.fs+" "+a.translate(d.kind)), query) {
			continue
		}
		d.Caption = d.Title
		if vol := filepath.VolumeName(d.Name); len(vol) == 2 && vol[1] == ':' {
			d.Volume = "(" + strings.ToUpper(vol) + ")"
			d.Caption = strings.TrimSuffix(d.Title, " "+d.Volume)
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
	if v.Computer && v.DrivePicked > 0 && v.DrivePicked <= len(v.Drives) {
		return v.Drives[v.DrivePicked-1].Name
	}
	return ""
}

func (a *app) restoreDrive(root string) {
	if root != "" && a.v.Computer {
		a.v.selectVolume(root)
		a.refreshPreview()
	}
}

func (v *view) selectVolume(root string) {
	v.DrivePicked = 0
	if root != "" {
		for i, d := range v.Drives {
			if strings.EqualFold(root, d.Name) {
				v.DrivePicked = i + 1
				break
			}
		}
	}
}

func (a *app) describeDrives(p *preview) {
	v := &a.v
	if v.pickedVolume() == "" {
		p.Info = fmt.Sprintf("%d 个驱动器", len(v.Drives))
		for _, d := range v.Drives {
			desc := a.translate(d.kind)
			if d.total > 0 {
				desc = fmt.Sprintf(a.translate("%s 可用"), driveSize(d.free))
			}
			p.pair(d.Name, desc)
		}
		return
	}
	d := v.Drives[v.DrivePicked-1]
	p.Title = d.Title
	p.Info = a.translate(d.kind)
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
