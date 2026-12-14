package main

import (
	"path"
	"path/filepath"
	"strings"
)

// Address each archive boundary by its real member name. Nested readers may
// point to a temporary copy or have no filesystem path at all.
func (a *app) archiveAddress() string {
	if len(a.parents) == 0 {
		return a.b.file
	}
	var s strings.Builder
	s.WriteString(a.parents[0].b.file)
	for _, level := range a.parents {
		s.WriteString("!/")
		s.WriteString(level.b.items[level.member].name)
	}
	return s.String()
}

func (a *app) currentAddress() string {
	if a.b.local {
		return a.b.file
	}
	name := a.archiveAddress()
	if a.nav.dir != rootID {
		name += "!/" + path.Clean(a.b.items[a.nav.dir].name)
	}
	return name
}

// A typed address is a navigation request. Never dispatch it to the OS
// shell or execute the selected document.
func (a *app) jump(text string) {
	if a.v.Screen != "list" || a.b == nil {
		return
	}
	text = strings.TrimSpace(text)
	if len(text) >= 2 && text[0] == '"' && text[len(text)-1] == '"' {
		text = text[1 : len(text)-1]
	}
	if text == "" || strings.ContainsAny(text, "\x00\r\n") {
		a.status("路径无效", true)
		return
	}
	if text == ".." {
		a.navigate(command{Op: "up"})
		return
	}
	if filepath.Separator == '\\' && len(text) == 2 && filepath.VolumeName(text) == text && text[1] == ':' {
		text += "\\"
	}
	name := filepath.ToSlash(text)
	if !a.b.local {
		prefix := filepath.ToSlash(a.archiveAddress())
		if name == prefix {
			a.browse(rootID, true)
			a.status("就绪", false)
			return
		}
		if rel, ok := strings.CutPrefix(name, prefix+"!/"); ok {
			a.jumpInside(rel)
			return
		}
		if strings.HasPrefix(name, "/") && !strings.HasPrefix(name, "//") {
			if _, ok := a.findFolder(name); ok || filepath.Separator == '\\' {
				a.jumpInside(name)
				return
			}
		}
		if !filepath.IsAbs(text) {
			rel := strings.ReplaceAll(text, "\\", "/")
			if a.nav.dir != rootID && !strings.HasPrefix(rel, "/") {
				rel = path.Join(a.b.items[a.nav.dir].name, rel)
			}
			a.jumpInside(rel)
			return
		}
	}
	if len(a.edit.copies) > 0 {
		a.review(func() { a.jump(text) })
		return
	}
	if a.b.local && !filepath.IsAbs(text) {
		name = filepath.ToSlash(filepath.Join(a.b.file, text))
	}
	if outer, rest, ok := strings.Cut(name, "!/"); ok && nestedArchive(outer) {
		a.openInput(&archiveInput{file: filepath.FromSlash(outer), member: -1, inside: rest}, "")
		return
	}
	a.explore(filepath.FromSlash(name), "", "address")
}

func (a *app) findFolder(name string) (int, bool) {
	name = path.Clean("/" + name)
	id := rootID
	if name == "/" {
		return id, true
	}
	for _, part := range strings.Split(name[1:], "/") {
		found := false
		for _, child := range a.b.tree.dirs[id].dirs {
			if path.Base(a.b.items[child].name) == part {
				id, found = child, true
				break
			}
		}
		if !found {
			return 0, false
		}
	}
	return id, true
}

func (a *app) jumpInside(rel string) {
	if id, ok := a.findFolder(rel); ok {
		a.browse(id, true)
		a.status("就绪", false)
		return
	}
	name, rest, _ := strings.Cut(rel, "!/")
	name = strings.TrimPrefix(path.Clean("/"+name), "/")
	if nestedArchive(name) {
		for i := range a.b.items {
			if e := &a.b.items[i]; !e.dir && path.Clean(e.name) == name {
				if a.b.tree.parents[i] != a.nav.dir {
					a.browse(a.b.tree.parents[i], true)
				}
				a.openMemberAt(i, rest)
				return
			}
		}
	}
	a.status("找不到包内目录", true)
}
