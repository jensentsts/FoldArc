//go:build !portable

package main

import (
	"context"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func isDriveRoot(p string) bool {
	return len(p) == 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/')
}

// Keys come from our local navigation model. In particular an archive
// member, an unsaved destination or clipboard text cannot name a Shell item.
func (a *app) locationKey() string {
	b := a.b
	if b == nil || a.v.ShelfTop || a.v.Vacant {
		return ""
	}
	if a.v.Computer {
		return pcPath
	}
	if b.local && iconPath(b.file) {
		return b.file
	}
	if t := a.activeTab(); t != nil && !b.nested && iconPath(t.file) {
		return t.file
	}
	return ""
}

func (a *app) nodeKey(n nodeView) string {
	switch {
	case n.TabID > shelfBase:
		return ""
	case n.TabID > 0:
		if iconPath(n.Hint) {
			return n.Hint
		}
	case a.v.Local && n.ID == computerNode:
		return pcPath
	case a.v.Local:
		if key := a.disk.nodes[n.ID]; key == recyclePath || iconPath(key) {
			return key
		}
	}
	return ""
}

// Address, sidebar, file list and inspector share one Shell result. Never
// write a transient asset handle into the book, history or source rows.
func (r *desktopAssets) decorateLocations(a *app, v *view, lookup func(string) string, wanted map[string]bool) {
	v.LocationIcon = lookup(a.locationKey())
	if v.Computer {
		for i, drive := range v.Drives {
			if key := lookup(drive.Name); key != "" {
				v.Drives = writableSlice(v.Drives, a.v.Drives)
				v.Drives[i].Thumb = key
			}
		}
		if v.pickedVolume() != "" {
			v.Preview.FileIcon = v.Drives[v.DrivePicked-1].Thumb
		} else {
			v.Preview.FileIcon = v.LocationIcon
		}
	} else if v.Selected == 0 && v.Preview.Kind == "summary" && (v.Local || v.Dir == rootID) {
		v.Preview.FileIcon = v.LocationIcon
	}
	for i, row := range v.Rows {
		if row.Thumb != "" {
			continue
		}
		if key := lookup(a.iconKey(row)); key != "" {
			v.Rows = writableSlice(v.Rows, a.v.Rows)
			v.Rows[i].Thumb = key
		}
		if v.Selected == 1 && row.Mark != "" && (v.Preview.Kind == "info" || row.Icon == "dir" && (v.Local || v.Draft)) {
			v.Preview.FileIcon = v.Rows[i].Thumb
		}
	}
	for i, n := range v.Tree {
		key := a.nodeKey(n)
		if key != "" && (wanted[key] || len(wanted) < 320) {
			if thumb := lookup(key); thumb != "" && thumb != n.Thumb {
				v.Tree = writableSlice(v.Tree, a.v.Tree)
				v.Tree[i].Thumb = thumb
			}
		}
	}
}

var stockInfo = windows.NewLazySystemDLL("shell32.dll").NewProc("SHGetStockIconInfo")

// SHGetStockIconInfo returns the stock artwork of the installed Windows
// version, even if a device has no media or the individual icon is missing.
func stockArtwork(id uintptr) []byte {
	var info struct {
		size            uint32
		icon            uintptr
		sysIndex, index int32
		path            [windows.MAX_PATH]uint16
	}
	info.size = uint32(unsafe.Sizeof(info))
	hr, _, _ := stockInfo.Call(id, 0x100, uintptr(unsafe.Pointer(&info))) // SHGSI_ICON
	if int32(hr) < 0 || info.icon == 0 {
		return nil
	}
	return iconArtwork(info.icon, nil)
}

func deviceArtwork(key string) []byte {
	if key == recyclePath {
		if png := objectArtwork("::{645FF040-5081-101B-9F08-00AA002F954E}", nil); len(png) > 0 {
			return png
		}
		return stockArtwork(31)
	}
	if key == pcPath {
		// Parsing name of FOLDERID_ComputerFolder.
		if png := objectArtwork("::{20D04FE0-3AEA-1069-A2D8-08002B30309D}", nil); len(png) > 0 {
			return png
		}
		return stockArtwork(94) // SIID_DESKTOPPC
	}
	root, err := windows.UTF16PtrFromString(key)
	if err != nil {
		return nil
	}
	defer quietDrives()()
	t := windows.GetDriveType(root)
	var stock uintptr
	switch t {
	case windows.DRIVE_REMOTE:
		return stockArtwork(9) // SIID_DRIVENET, no network I/O
	case windows.DRIVE_CDROM:
		return stockArtwork(11)
	case windows.DRIVE_REMOVABLE:
		stock = 7
	case windows.DRIVE_FIXED:
		stock = 8
	case windows.DRIVE_RAMDISK:
		stock = 12
	default:
		return stockArtwork(58)
	}
	if png := objectArtwork(key, nil); len(png) > 0 {
		return png
	}
	if png := shellArtwork(key, 0x100, nil); len(png) > 0 {
		return png
	}
	return stockArtwork(stock)
}

func loadShellIcon(k string) (icon shellTile) {
	// A malformed bitmap or icon returned by the shell should affect one
	// entry only. An empty result leaves its built-in file type glyph intact.
	defer func() {
		if recover() != nil {
			icon = shellTile{}
		}
	}()
	switch {
	case k == recyclePath || k == pcPath || isDriveRoot(k):
		icon.data = deviceArtwork(k)
	case iconPath(k):
		if strings.EqualFold(filepath.Ext(k), ".lnk") {
			// Keep the Shell's link overlay, not just the target image.
			icon.data = shellArtwork(k, 0x8100, &icon.bitmap)
		} else {
			icon.data = objectArtwork(k, &icon.bitmap)
		}
		if len(icon.data) == 0 {
			icon.data = shellArtwork(k, 0x100, &icon.bitmap)
		}
	case strings.HasPrefix(k, "type."):
		icon.data = shellArtwork(k, 0x110, &icon.bitmap)
	}
	return icon
}

// A folder may be opened directly without ever visiting This PC. Populate
// those sidebar captions independently of file enumeration. Device changes
// update the current window in place, preserving selection by path.
func (m *listMouse) syncDevices() {
	a := m.a
	changed := !m.devicesChanged.IsZero()
	if (!changed && a.disk.volumes != nil) || m.scanningDevices || !a.v.Local || !m.enabled() || m.expanded || changed && time.Now().Before(m.devicesChanged) {
		return
	}
	m.scanningDevices = true
	m.devicesChanged = time.Time{}
	book := a.b
	go func() {
		drives := scanDrives(context.Background())
		a.update <- func() {
			m.scanningDevices = false
			if !m.devicesChanged.IsZero() {
				return
			}
			if book != a.b || !a.v.Local || !m.enabled() || m.expanded {
				if changed {
					m.devicesChanged = time.Now()
				}
				return
			}
			if changed {
				m.assets.resetDevices()
			}
			a.applyDevices(drives)
		}
	}()
}

func (r *desktopAssets) resetDevices() {
	if r.stopIcons != nil {
		r.stopIcons()
	}
	r.iconRequest = ""
	for k := range r.icons {
		if iconPath(k) || k == pcPath || k == recyclePath {
			delete(r.icons, k)
		}
	}
}

func (a *app) applyDevices(drives []driveView) {
	a.disk.volumes = drives
	if a.v.Computer {
		a.b.drives = drives
	}
	a.treeRows()
	if a.v.Computer {
		a.rows()
		a.refreshPreview()
	}
}
