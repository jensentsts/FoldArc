package main

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewFileTemplates(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	dir := t.TempDir()
	a.explore(dir, "", "start")
	awaitOpen(t, a)
	for i, f := range newFileTypes {
		a.act(command{Op: "newFile", Index: i + 1})
		name := "样例"
		if f.Ext == "" {
			name = "自定义.log"
		}
		reply(t, a, 1, name)
		b, err := os.ReadFile(filepath.Join(dir, name+f.Ext))
		must(t, err)
		switch f.Ext {
		case ".docx", ".xlsx", ".pptx":
			verifyNewOffice(t, b, f.Ext)
		case ".json":
			if strings.TrimSpace(string(b)) != "{}" {
				t.Fatal("invalid json")
			}
		case ".html":
			if !strings.Contains(string(b), "</html>") {
				t.Fatal("invalid html")
			}
		default:
			if len(b) != 0 {
				t.Fatal("expected empty file")
			}
		}
	}
}
func verifyNewOffice(t *testing.T, data []byte, ext string) {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	must(t, err)
	seen := map[string]bool{}
	for _, f := range z.File {
		r, err := f.Open()
		must(t, err)
		d := xml.NewDecoder(r)
		for {
			_, err = d.Token()
			if err == io.EOF {
				break
			}
			must(t, err)
		}
		must(t, r.Close())
		seen[f.Name] = true
	}
	for _, key := range []string{"[Content_Types].xml", "_rels/.rels", map[string]string{".docx": "word/document.xml", ".xlsx": "xl/worksheets/sheet1.xml", ".pptx": "ppt/slides/slide1.xml"}[ext]} {
		if !seen[key] {
			t.Fatal("missing", key)
		}
	}
}

func TestNewFilesInDraftAndSubfolder(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	workspaceStep(t, a, "new", 0)
	a.act(command{Op: "newFolder"})
	reply(t, a, 1, "资料")
	a.act(command{Op: "newFile", Index: 3})
	reply(t, a, 1, "报告")
	if len(a.files) != 2 {
		t.Fatal(a.v.Status)
	}
	a.v.Options.Destination = filepath.Join(t.TempDir(), "test.zip")
	workspaceStep(t, a, "save", 0)
	verifyNewOffice(t, []byte(member(t, a.b, "报告.docx")), ".docx")
	enterNamed(t, a, "资料")
	a.act(command{Op: "newFile", Index: 4})
	reply(t, a, 1, "预算")
	verifyNewOffice(t, []byte(member(t, a.b, "资料/预算.xlsx")), ".xlsx")
	a.act(command{Op: "newFile", Index: 4})
	reply(t, a, 1, "预算.XLSX")
	if a.v.Dialog == nil || a.v.Dialog.Note == "" {
		t.Fatal("expected name collision")
	}
	reply(t, a, 0, "")
	workspaceStep(t, a, "toggleLock", 0)
	reply(t, a, 1, "")
	reply(t, a, 1, "")
	if !a.v.ReadOnly || a.v.Dirty || a.nav.dir < 0 {
		t.Fatal("failed to save and lock", a.v.Status)
	}
	verifyNewOffice(t, []byte(member(t, a.b, "资料/预算.xlsx")), ".xlsx")
	for _, op := range []string{"newFile", "newFolder", "newEmptyZip"} {
		a.act(command{Op: op})
		if !a.v.Failed || a.v.Dialog != nil {
			t.Fatal("write in read-only mode", op)
		}
	}
}
