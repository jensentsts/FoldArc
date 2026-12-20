package main

import (
	"os"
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
// shell or execute a document. A known namespace entry can be opened by ID.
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
	dest, ok := resolveLocation(text)
	if !ok {
		a.status("路径无效", true)
		return
	}
	switch dest.kind {
	case locationCollection:
		a.explore(dest.address, "", "address")
		return
	case shellTarget:
		if err := openLocation(dest.address); err != nil {
			a.status(err.Error(), true)
		}
		return
	}
	text = dest.address
	if text == ".." {
		a.navigate(command{Op: "up"})
		return
	}
	name := filepath.ToSlash(text)
	if !a.b.local && !a.v.Vacant {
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
		if rel, ok := strings.CutPrefix(name, prefix+"/"); ok && a.b.kind != "folder" {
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
	a.explore(filepath.FromSlash(name), "", "address")
}

// Called off the UI thread only after the complete filesystem path failed.
// Accept both Explorer-style paths and FoldArc's explicit !/ separators.
// An existing directory called "archive.zip" always wins over its suffix.
func archiveAncestor(full string) *archiveInput {
	// Backslashes are legal filename characters on Unix. Keep the on-disk
	// prefix intact and normalize only the suffix of a confirmed archive.
	volume := len(filepath.VolumeName(full))
	for end := len(full); end > volume; end = strings.LastIndexAny(full[:end], `/\`) {
		prefix := full[:end]
		outer, explicit := strings.CutSuffix(prefix, "!")
		if (!explicit && end == len(full)) || !nestedArchive(outer) {
			continue
		}
		if st, err := os.Stat(outer); err == nil && st.Mode().IsRegular() {
			inside := strings.TrimLeft(full[end:], `/\`)
			return &archiveInput{file: outer, member: -1, inside: strings.ReplaceAll(inside, `\`, "/")}
		}
	}
	return nil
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
	// Resolve only children on this route, including inner.zip/subfolder.
	parts := strings.Split(strings.TrimPrefix(path.Clean("/"+rel), "/"), "/")
	dir := rootID
	for index, part := range parts {
		found := false
		for _, i := range a.b.tree.dirs[dir].children {
			e := &a.b.items[i]
			base := path.Base(e.name)
			if e.dir && base == part {
				dir, found = i, true
				break
			}
			if !e.dir && base == strings.TrimSuffix(part, "!") && nestedArchive(e.name) {
				rest := strings.Join(parts[index+1:], "/")
				if a.sources != nil {
					a.openInput(&archiveInput{file: a.sources.paths[i], member: -1, inside: rest}, "")
					return
				}
				if dir != a.nav.dir {
					a.browse(dir, true)
				}
				a.openMemberAt(i, rest)
				return
			}
		}
		if !found {
			break
		}
	}
	a.status("找不到包内目录", true)
}
