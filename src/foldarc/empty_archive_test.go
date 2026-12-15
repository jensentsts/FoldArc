package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func checkEmptyZIP(t *testing.T, data []byte) {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	must(t, err)
	if len(z.File) != 0 {
		t.Fatal("not an empty zip")
	}
}

func TestNewEmptyZipTargets(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	dir := t.TempDir()
	a.explore(dir, "", "start")
	awaitOpen(t, a)
	if a.present().EmptyArchive {
		t.Fatal("empty local folder labeled archive")
	}
	workspaceStep(t, a, "newEmptyZip", 0)
	reply(t, a, 1, "child")
	first, err := os.ReadFile(filepath.Join(dir, "child.zip"))
	must(t, err)
	checkEmptyZIP(t, first)
	if !a.v.Local || len(a.tabs) != 0 || len(a.selection) != 1 {
		t.Fatal("local creation changed workspace")
	}
	workspaceStep(t, a, "newEmptyZip", 0)
	reply(t, a, 1, "child.zip")
	if a.v.Dialog == nil {
		t.Fatal("existing file collision")
	}
	reply(t, a, 0, "")
	workspaceStep(t, a, "archives", 0)
	if !a.v.Vacant || len(a.tabs) != 0 {
		t.Fatal("workspace created a draft")
	}
	workspaceStep(t, a, "new", 0)
	if !a.v.Draft || !a.present().EmptyArchive {
		t.Fatal("new empty draft", a.v.Dir)
	}
	root := a.v.TabID
	dest := a.v.Options.Destination
	workspaceStep(t, a, "newEmptyZip", 0)
	reply(t, a, 1, "inner.zip")
	if a.v.Failed || len(a.files) != 1 || a.v.TabID != root || a.v.Options.Destination != dest {
		t.Fatal("staging changed root or destination", a.v.Status)
	}
	if _, err := os.Stat(filepath.Join(dir, "inner.zip")); !os.IsNotExist(err) {
		t.Fatal("wrote inner archive to local folder")
	}
	workspaceStep(t, a, "save", 0)
	checkEmptyZIP(t, []byte(member(t, a.b, "inner.zip")))
	a.explore(dir, "", "dir")
	awaitOpen(t, a)
	workspaceStep(t, a, "archives", 0)
	if a.v.TabID != root || len(a.tabs) != 1 || !a.v.HasArchive {
		t.Fatal("archives did not restore last tab", a.v.Status)
	}
	workspaceStep(t, a, "new", 0)
	a.v.Options.Destination = filepath.Join(dir, "empty-root.zip")
	a.v.Options.Format = 0
	workspaceStep(t, a, "save", 0)
	if !a.v.HasArchive || !a.present().EmptyArchive || a.v.TabID == root {
		t.Fatal("empty independent root", a.v.Status)
	}
	data, err := os.ReadFile(filepath.Join(dir, "empty-root.zip"))
	must(t, err)
	checkEmptyZIP(t, data)
}

func TestEmptyNestedZipUsesCurrentFolderAndDefersWrite(t *testing.T) {
	a := demoBook(t, "folder/")
	workspaceStep(t, a, "dir", a.order[0])
	if a.present().EmptyArchive {
		t.Fatal("empty subdirectory is a folder")
	}
	a.act(command{Op: "newEmptyZip"})
	if !a.v.Failed || a.v.Dialog != nil {
		t.Fatal("created in locked archive")
	}
	workspaceStep(t, a, "toggleLock", 0)
	file := a.b.file
	before, err := os.ReadFile(file)
	must(t, err)
	workspaceStep(t, a, "newEmptyZip", 0)
	reply(t, a, 1, "inner")
	awaitOpen(t, a)
	checkEmptyZIP(t, []byte(member(t, a.b, "folder/inner.zip")))
	now, err := os.ReadFile(file)
	must(t, err)
	if !a.v.Dirty || !bytes.Equal(before, now) {
		t.Fatal("nested creation didn't defer save")
	}
	workspaceStep(t, a, "save", 0)
	reply(t, a, 1, "")
	checkEmptyZIP(t, []byte(member(t, a.b, "folder/inner.zip")))
}

func TestAddInputsNeverOpensDocumentOrZIP(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	dir := t.TempDir()
	doc := workspaceFixture(t, dir, "data.xlsx", "xl/workbook.xml")
	zipPath := workspaceFixture(t, dir, "nested.zip")
	sub := filepath.Join(dir, "folder")
	must(t, os.Mkdir(sub, 0700))
	workspaceStep(t, a, "new", 0)
	a.addInputs([]string{doc, sub})
	a.drop([]string{zipPath, workspaceFixture(t, dir, "second.zip")})
	if len(a.tabs) != 1 || len(a.files) != 4 || !a.v.Draft || a.v.Opening {
		t.Fatal("selection escaped draft")
	}
}
