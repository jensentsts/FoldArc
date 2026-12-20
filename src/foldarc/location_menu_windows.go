//go:build !portable

package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"
)

// Resolve drive tiles against the same grid used by layout and arrow keys.
// The heading, unused cells, and scroll gutter belong to the background.
func (g driveLayout) indexAt(first bounds, x, y float32, n int) int {
	if n == 0 || g.Columns < 1 || g.Tile < 1 || g.Height < 1 || first.b <= first.t || x < first.l || y < first.t {
		return -1
	}
	col, row := int((x-first.l)/float32(g.Tile)), int((y-first.t)/float32(g.Height))
	i := row*g.Columns + col
	if col >= g.Columns || i < 0 || i >= n {
		return -1
	}
	return i
}

func (m *listMouse) driveAt(x, y float32) int {
	return m.geometry.Drive.indexAt(m.rect(m.find("driveTile")), x, y, len(m.a.v.Locations))
}

func (m *listMouse) driveMenuAt(i int, x, y float32) bool {
	if i >= 0 && i < len(m.a.v.Locations) && m.a.v.Locations[i].Picked && m.a.v.LocationCount > 1 {
		m.menuPath = m.a.v.locationPaths()
		return m.popup("locationGroupMenu", x, y)
	}
	m.a.act(command{Op: "pickLocation", Index: i})
	if i >= 0 && i < len(m.a.v.Locations) && m.a.v.Locations[i].Virtual {
		m.menuPath = m.a.v.Locations[i].Name
		return m.popup("locationMenu", x, y)
	}
	m.menuPath = m.a.v.pickedVolume()
	if m.menuPath == "" {
		m.menuPath = systemRoot().address
		return m.popup("rootBackgroundMenu", x, y)
	}
	return m.popup("driveMenu", x, y)
}

// Keep the clicked target, independently of the folder displayed in the
// list. Right-clicking a different branch must not navigate to it.
func (m *listMouse) treeMenuFor(n *nodeView) string {
	a := m.a
	m.menuPath = ""
	m.menuMember, m.menuVisit = -1, a.v.Visit
	a.menuTab = 0
	if n == nil {
		return "treeMenu"
	}
	a.menuTab = n.TabID
	switch {
	case n.TabID > shelfBase:
		return "shelfMenu"
	case n.TabID != 0:
		if f := a.folderRoot(n.TabID); f != nil {
			m.menuPath = f.dir
			return "folderRootMenu"
		}
		if t := a.tab(n.TabID); t != nil && filepath.IsAbs(t.file) {
			m.menuPath = t.file
			return "savedRootMenu"
		}
		return "rootMenu"
	case a.v.Local && n.ID == systemRootNode:
		m.menuPath = systemRoot().address
		return "rootLocationMenu"
	case a.v.Local && a.disk.nodes[n.ID] != "":
		m.menuPath = a.disk.nodes[n.ID]
		if m.menuPath == recyclePath {
			return "binMenu"
		}
		if !isDriveRoot(m.menuPath) {
			return "treeFolderMenu"
		}
		return "driveMenu"
	case !a.v.Local && a.b != nil && n.ID >= 0 && n.ID < len(a.b.items) && a.b.items[n.ID].dir:
		if a.sources != nil {
			if n.ID < len(a.sources.paths) && filepath.IsAbs(a.sources.paths[n.ID]) {
				m.menuPath = a.sources.paths[n.ID]
				return "treeSourceMenu"
			}
			return "treeMenu"
		}
		m.menuMember = n.ID
		return "memberMenu"
	}
	return "treeMenu"
}

func (m *listMouse) desktopMenu(kind string) string {
	a := m.a
	if a.v.Vacant && kind == "emptyMenu" {
		return "workspaceEmptyMenu"
	}
	if kind == "galleryMenu" && a.b != nil && a.b.local {
		return "localGalleryMenu"
	}
	if a.v.Shelf != 0 && strings.HasPrefix(kind, "local") {
		if kind == "localEmptyMenu" {
			if a.v.Shelf >= stationID {
				return "stationEmptyMenu"
			}
			return "clipEmptyMenu"
		}
		if !a.v.ShelfTop {
			if len(a.selection) > 1 {
				return "shelfChildManyMenu"
			}
			return "shelfChildMenu"
		}
		if len(a.selection) > 1 {
			return "shelfManyMenu"
		}
		if a.v.Shelf == clipID {
			return "clipItemMenu"
		}
		return "stationItemMenu"
	}
	if kind == "localManyMenu" {
		for id := range a.selection {
			e := a.b.items[id]
			if !e.dir && nestedArchive(e.name) {
				return kind
			}
		}
		return "mixedFilesMenu"
	}
	if kind == "localMenu" && len(a.selection) == 1 && a.b.shelf == nil {
		for id := range a.selection {
			if id < 0 || id >= len(a.b.items) {
				return "localEmptyMenu"
			}
			if p := a.shellPaths(); len(p) == 1 {
				m.menuPath = p[0]
				e := a.b.items[id]
				switch {
				case e.dir:
					return "diskFolderMenu"
				case nestedArchive(e.name):
					return "diskArchiveMenu"
				case localProgram(e.name):
					if strings.EqualFold(filepath.Ext(e.name), ".lnk") {
						return "diskLinkMenu"
					}
					return "diskProgramMenu"
				default:
					return "diskOtherMenu"
				}
			}
		}
	}
	return kind
}

func (m *listMouse) menuAnchor(x, y float32) {
	k := scaleFor(owner)
	pt := [2]int32{int32(x / k), int32(y / k)}
	user.NewProc("ClientToScreen").Call(owner, uintptr(unsafe.Pointer(&pt[0])))
	m.menuX, m.menuY = pt[0], pt[1]
}
func (m *listMouse) keyboardAnchor() (float32, float32) {
	if m.expanded {
		return 52, 78
	}
	if m.a.v.Collection {
		r := m.rect(m.find("driveScroll"))
		g := m.geometry.Drive
		if i := m.a.v.LocationPicked - 1; i >= 0 && g.Columns > 0 {
			b := m.rect(m.find("driveTile"))
			return b.l + float32(i%g.Columns*g.Tile) + 54, min(r.b-8, max(r.t+8, b.t+float32(i/g.Columns*g.Height)+36))
		}
		return r.l + 56, r.t + 38
	}
	r := m.rect(m.scroll)
	first := m.firstRect()
	for i, row := range m.a.v.Rows {
		if m.a.selection[row.ID] {
			slot := i + m.a.v.mountedLead()
			return first.l + float32(slot%m.across()*m.geometry.Tile) + 48, min(r.b-8, max(r.t+8, first.t+(float32(slot/m.across())+.5)*(first.b-first.t)))
		}
	}
	return r.l + 56, r.t + 14
}

func (m *listMouse) keyboardShell() {
	m.menuAnchor(m.keyboardAnchor())
	m.enqueue(command{Op: "moreShell"})
}

// Only genuine filesystem objects are passed to Windows. Never resolve
// a ZIP member against the host working directory or a preview's temp file.
func (a *app) shellPaths() []string {
	if a.b == nil || a.v.Vacant {
		return nil
	}
	if a.v.Collection {
		if v := a.v.pickedVolume(); v != "" {
			if strings.HasPrefix(v, "::{") || a.v.LocationCount > 1 {
				return nil
			}
			return []string{v}
		}
		return []string{systemRoot().address}
	}
	if !a.b.local && a.sources == nil {
		return nil
	}
	selected := a.actionSelection()
	if len(selected) == 0 {
		if a.b.local && filepath.IsAbs(a.b.file) {
			return []string{a.b.file}
		}
		return nil
	}
	out := make([]string, 0, len(selected))
	// Follow the visible order for batch operations. Do not traverse a
	// large folder just to fetch one selected item's path.
	var ids []int
	if len(selected) > 1 {
		ids = make([]int, 0, len(selected))
		for _, id := range a.order {
			if selected[id] {
				ids = append(ids, id)
			}
		}
		if len(ids) != len(selected) {
			return nil
		}
	} else {
		for id := range selected {
			ids = append(ids, id)
		}
	}
	for _, id := range ids {
		if id < 0 || id >= len(a.b.items) {
			return nil
		}
		var p string
		if a.sources != nil {
			if id >= len(a.sources.paths) {
				return nil
			}
			p = a.sources.paths[id]
		} else {
			name := a.b.items[id].name
			if !filepath.IsLocal(name) || filepath.Base(name) != name {
				return nil
			}
			var err error
			p, err = a.b.localPath(name)
			if err != nil {
				return nil
			}
		}
		if !filepath.IsAbs(p) {
			return nil
		}
		out = append(out, p)
	}
	return out
}

func (m *listMouse) locationAction(op string) {
	a, p := m.a, m.menuPath
	var err error
	switch op {
	case "openMember", "memberProps", "memberCopy":
		id := m.menuMember
		if a.b == nil || a.b.local || a.sources != nil || a.v.Visit != m.menuVisit || id < 0 || id >= len(a.b.items) || !a.b.items[id].dir {
			return
		}
		switch op {
		case "openMember":
			m.enqueue(command{Op: "dir", Index: id})
		case "memberCopy":
			if err = copyPathText(a.b.items[id].name); err == nil {
				a.status("已复制包内路径", false)
			}
		case "memberProps":
			a.archiveProperties(map[int]bool{id: true})
		}
	case "pinTarget":
		if p != "" && p != systemRoot().address {
			a.pinFolder(p)
			a.treeRows()
			a.status("已加入文件工作台", false)
		}
	case "openTarget":
		if strings.HasPrefix(p, "::{") {
			err = openLocation(p)
		} else if p != "" {
			a.explore(p, "", "dir")
		}
	case "showTarget":
		if p != "" {
			m.startShellDialog([]string{p}, "reveal")
		}
	case "systemFolder":
		if a.b != nil && a.b.local && !a.v.Collection && len(a.actionSelection()) > 0 {
			if items := a.shellPaths(); len(items) > 0 {
				m.startShellDialog(items, "reveal")
				return
			}
		}
		a.act(command{Op: "systemFolder"})
	case "exploreTarget":
		if p != "" {
			err = launch(p)
		}
	case "copyTarget":
		if err = copyPathText(p); err == nil {
			a.status("已复制路径", false)
		}
	case "properties", "moreShell", "shareFiles", "targetProps", "targetShell":
		var files []string
		if op == "targetProps" || op == "targetShell" {
			if p != "" {
				files = []string{p}
			}
		} else {
			files = a.shellPaths()
		}
		switch {
		case len(files) == 0:
			if op == "properties" && a.b != nil && !a.b.local && a.sources == nil && !a.v.Vacant {
				a.archiveProperties(a.actionSelection())
			} else {
				a.status("请选择文件或文件夹", true)
			}
		case files[0] == systemRoot().address:
			err = launch("ms-settings:about")
		default:
			m.startShellDialog(files, op)
		}
	}
	if err != nil {
		a.status(err.Error(), true)
	}
}

// Keep the filename visible even if the parent path exceeds the field.
// Copy operations always use the original, unabridged value.
func propertyPath(s string) string {
	display := []rune(strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(s))
	if len(display) <= 40 {
		return string(display)
	}
	return string(display[:9]) + "…" + string(display[len(display)-29:])
}

func (a *app) archiveProperties(selected map[int]bool) {
	p := preview{}
	tr := a.translate
	p.pair(tr("压缩包"), propertyPath(a.archiveAddress()))
	label := a.v.Title
	if len(selected) > 1 {
		label = fmt.Sprintf(tr("已选 %d 项"), len(selected))
		p.pair(tr("解压后"), size(a.selectedSize()))
	} else {
		id := a.nav.dir
		for k := range selected {
			id = k
		}
		inner := "/"
		if id >= 0 && id < len(a.b.items) {
			e := a.b.items[id]
			inner = e.name
			label = filepath.Base(e.name)
			if !e.dir {
				p.pair(tr("类型"), typeName(e))
				p.pair(tr("解压后"), size(e.size))
				if e.packed >= 0 {
					p.pair(tr("压缩后"), size(e.packed))
				}
				if zip := a.b.rawZIP; zip != nil && id < len(zip.File) && !a.b.encrypted && a.b.projection == nil {
					p.pair("CRC32", fmt.Sprintf("%08X", zip.File[id].CRC32))
				} else if e.crc != 0 {
					p.pair("CRC32", fmt.Sprintf("%08X", e.crc))
				}
			}
			if !e.mod.IsZero() {
				p.pair(tr("修改时间"), e.mod.Format("2006-01-02 15:04:05"))
			}
		}
		if a.b.tree != nil && a.b.tree.dirs[id] != nil {
			d := a.b.tree.dirs[id]
			p.pair(tr("文件"), fmt.Sprint(d.files))
			p.pair(tr("文件夹"), fmt.Sprint(d.folders))
			p.pair(tr("解压后"), size(d.bytes))
			if d.packed >= 0 {
				p.pair(tr("压缩后"), size(d.packed))
			}
		}
		p.pair(tr("包内位置"), propertyPath(inner))
	}
	// Resolve the copied paths on demand. A large selection must not
	// allocate a newline-separated list just to show the properties dialog.
	copyLabel := "复制路径"
	if len(selected) > 0 {
		copyLabel = "复制包内路径"
	}
	a.ask(decision{Title: "属性", Detail: shorten(strings.Join(strings.Fields(label), " "), 84), Fields: p.Lines, Primary: "确定", Secondary: copyLabel}, func(i int, _ string) {
		if i == 2 {
			location := a.currentAddress()
			if len(selected) == 1 {
				for id := range selected {
					location = a.b.items[id].name
				}
			} else if len(selected) > 1 {
				location = a.copyText(false)
			}
			if err := copyPathText(location); err != nil {
				a.status(err.Error(), true)
			} else {
				a.status("已复制路径", false)
			}
		}
	})
}
