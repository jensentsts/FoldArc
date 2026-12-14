package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestDraftDestinationAndPacking(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "测试.txt")
	sub := filepath.Join(dir, "folder")
	must(t, os.WriteFile(f, []byte("one"), 0600))
	must(t, os.Mkdir(sub, 0700))
	must(t, os.WriteFile(filepath.Join(sub, "child.txt"), []byte("two"), 0600))
	a := newApp()
	defer a.shutdown()
	a.stage([]string{f})
	d := a.sources.draft
	if got := d.options.Destination; got != filepath.Join(dir, "测试.zip") {
		t.Fatal(got)
	}
	// The output lives outside the selected folder and never belongs to
	// the source tree. No picker should open when the user starts packing.
	out := filepath.Join(t.TempDir(), "my.release")
	d.options.Destination = out + ".zip"
	d.changeFormat(2)
	if got := d.options.Destination; got != out+".tar.gz" {
		t.Fatal(got)
	}
	d.changeFormat(0)
	stepHistory(t, a, "browseSources", "list")
	a.act(command{Op: "all"})
	stepHistory(t, a, "joinDraft", "create")
	if len(a.files) != 2 || a.v.Options.Destination != out+".zip" {
		t.Fatal(a.files, a.v.Options)
	}
	a.act(command{Op: "save", Mode: "normal", Format: "zip"})
	awaitOpen(t, a)
	if a.v.Result != out+".zip" || a.v.Failed {
		t.Fatal(a.v.Result, a.v.Status)
	}
	z, err := zip.OpenReader(a.v.Result)
	must(t, err)
	for _, name := range []string{"folder/child.txt", "测试.txt"} {
		f, err := z.Open(name)
		must(t, err)
		must(t, f.Close())
	}
	must(t, z.Close())
	before, err := os.ReadFile(out + ".zip")
	must(t, err)
	must(t, os.WriteFile(f, []byte("new"), 0600))
	a.act(command{Op: "save", Mode: "normal", Format: "zip"})
	for a.v.Busy {
		(<-a.update)()
	}
	after, err := os.ReadFile(out + ".zip")
	must(t, err)
	if a.v.Failed || !a.v.HasArchive || a.sources != nil || !bytes.Equal(before, after) {
		t.Fatal("overwrote existing output", a.v.Status)
	}
	a.act(command{Op: "none"})
	a.act(command{Op: "select", Index: 0})
	a.act(command{Op: "delete"})
	reply(t, a, 1, "")
	if len(a.order) != 1 || a.v.Options.Destination != out+".zip" {
		t.Fatal(a.files, a.v.Options)
	}
	if data, err := os.ReadFile(f); err != nil || string(data) != "new" {
		t.Fatal("removed original")
	}
}

func TestDraftResumeAndDestinationIsolation(t *testing.T) {
	dir := images(t)
	a := newApp()
	defer a.shutdown()
	a.stage([]string{dir})
	out := filepath.Join(t.TempDir(), "手动命名.zip")
	a.v.Options.Destination = out
	a.act(command{Op: "enter", Index: 0})
	awaitOpen(t, a)
	a.act(command{Op: "select", Index: a.v.Rows[0].ID})
	target := a.v.Rows[0].Name
	stepHistory(t, a, "browseSources", "list")
	a.act(command{Op: "none"})
	stepHistory(t, a, "joinDraft", "create")
	if a.v.Dir != 0 || a.v.Selected != 1 || a.v.Rows[0].Name != target || a.v.Options.Destination != out {
		t.Fatal("lost active folder or selection", a.v.Dir, a.v.Selected, a.v.Options)
	}
	stepHistory(t, a, "removeSources", "create")
	if len(a.files) != 1 {
		t.Fatal("removed parent of nested selection")
	}
	stepHistory(t, a, "new", "create")
	if a.v.Options.Destination == out {
		t.Fatal("new draft inherited a manually chosen output")
	}
	stepHistory(t, a, "backDir", "create")
	if a.v.Options.Destination != out {
		t.Fatal("lost output")
	}
}

func TestDraftOutputValidation(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "release.txt")
	must(t, os.WriteFile(f, []byte("payload"), 0600))
	must(t, os.WriteFile(filepath.Join(dir, "release.tar.gz"), []byte("existing"), 0600))
	a := newApp()
	defer a.shutdown()
	a.stage([]string{f})
	d := a.sources.draft
	d.changeFormat(2)
	if d.options.Destination != filepath.Join(dir, "release (2).tar.gz") {
		t.Fatal(d.options.Destination)
	}
	for _, path := range []string{"", "relative", filepath.Join(dir, "missing", "file"), filepath.Join(dir, "a?b")} {
		d.options.Destination = path
		if _, err := d.output("tar.gz"); err == nil {
			t.Error("accepted", path)
		}
	}
	d.options.Destination = t.TempDir()
	d.changeFormat(0)
	if out, err := d.output("zip"); err != nil || out != filepath.Join(d.options.Destination, "release (2).zip") {
		t.Fatal(out, err)
	}
}
