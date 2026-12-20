package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
)

// Namespace identifiers are navigation tokens. Only the filesystem provider
// may normalize them as paths or pass them to directory IO.
type locationKind uint8

const (
	folderLocation locationKind = iota
	locationCollection
	shellTarget
)

type browserLocation struct {
	address         string
	kind            locationKind
	collectionTitle string
	icon            string
}

func describeLocation(address string) browserLocation {
	switch address {
	case recyclePath:
		return browserLocation{address: address, kind: shellTarget, collectionTitle: "回收站", icon: "trash"}
	case systemRoot().address:
		return systemRoot()
	}
	return browserLocation{address: address}
}
func (l browserLocation) displayIcon() string {
	if l.icon != "" {
		return l.icon
	}
	return folderIcon(l.address)
}
func (l browserLocation) collection() bool { return l.kind == locationCollection }
func (l browserLocation) filesystem() bool { return l.kind == folderLocation }
func (l browserLocation) absolute() (string, error) {
	if !l.filesystem() {
		return l.address, nil
	}
	return filepath.Abs(l.address)
}
func (l browserLocation) parent() string {
	if !l.filesystem() {
		return ""
	}
	parent := filepath.Dir(l.address)
	if parent == l.address {
		return systemRoot().address
	}
	return parent
}
func folderLabel(dir string) string {
	if l := describeLocation(dir); !l.filesystem() {
		return l.collectionTitle
	}
	if filepath.Dir(dir) == dir {
		return dir
	}
	return filepath.Base(dir)
}

func readDirectory(ctx context.Context, dir string) (*book, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch describeLocation(dir).kind {
	case shellTarget:
		return nil, os.ErrInvalid
	case locationCollection:
		volumes, providers := platformLocations(ctx)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return &book{file: dir, kind: "folder", local: true, drives: volumes, locations: providers}, nil
	}

	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b := &book{file: dir, kind: "folder", local: true}
	if err = scanDirectory(ctx, f, b); err != nil {
		return nil, err
	}
	// buildDiskTree produces the photo index and display order together.
	b.flat = true
	return b, nil
}

func (l browserLocation) presentCollection(a *app) bool {
	if !l.collection() {
		return false
	}
	v, b := &a.v, a.b
	v.CanUp = a.query != ""
	picked := v.rememberLocations()
	v.Locations = a.displayDrives(slices.Concat(b.drives, b.locations))
	v.restoreLocations(picked)
	v.Crumbs = []nodeView{{ID: rootID, Name: a.translate(l.collectionTitle), Icon: l.icon, Active: true}}
	if !a.cfg.HideTree {
		v.Tree = a.folderRows("")
	}
	return true
}

func (l browserLocation) openChild(a *app, index int) bool {
	if !l.collection() || index < 0 || index >= len(a.v.Locations) {
		return false
	}
	target := a.v.Locations[index].target()
	if target.kind == shellTarget {
		if err := openLocation(target.address); err != nil {
			a.status(err.Error(), true)
		}
	} else {
		a.explore(target.address, "", "dir")
	}
	return true
}

// Capabilities describe a provider, not the selection. The same rules
// guard keyboard and menu dispatch before any dialog or mutation starts.
type locationCapabilities struct{ Create, Files, Layout, Select bool }

func (a *app) browserCommands() locationCapabilities {
	if a.b != nil && a.b.local {
		return describeLocation(a.b.file).capabilities()
	}
	return locationCapabilities{Create: true, Files: true, Layout: true, Select: true}
}

func (l browserLocation) capabilities() locationCapabilities {
	if !l.filesystem() {
		return locationCapabilities{}
	}
	return locationCapabilities{Create: true, Files: true, Layout: true, Select: true}
}

func (c locationCapabilities) allows(op string) bool {
	switch op {
	case "newMenu", "contextNew", "newFolder", "newFile", "newEmptyZip", "paste":
		return c.Create
	case "pinFolder", "toFolder", "moveFolder", "packNow", "packEach", "trashLocal", "cutFiles", "copyFiles", "rename", "deleteLocal", "deleteForever", "joinDraft", "sendStation", "packSelection":
		return c.Files
	case "viewMenu", "contextView":
		return c.Layout
	case "invert":
		return c.Select
	}
	return true
}

func (l browserLocation) acceptsFiles() bool {
	return l.filesystem() && filepath.IsAbs(l.address)
}

func (l browserLocation) transferable() bool {
	return l.collection() || l.acceptsFiles()
}
