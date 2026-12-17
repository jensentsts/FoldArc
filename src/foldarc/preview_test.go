package main

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func previewZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := z.Create(name)
		must(t, err)
		_, err = w.Write([]byte(data))
		must(t, err)
	}
	must(t, z.Close())
	return buf.Bytes()
}

func TestPreviewContent(t *testing.T) {
	files := map[string]string{
		"readme.md": "# 春季\n|地点|时间|\n|---|---|\n|河边|16:00|",
		"data.csv":  "a,b,c\n1,\"two,2\",3\n",
		"list.json": "{\"id\":2}",
		"note.txt":  "\xff\xfe\x2d\x4e\x87\x65",
		"slide.pptx": string(previewZip(t, map[string]string{
			"ppt/slides/slide10.xml": "<p><t>末尾</t></p>",
			"ppt/slides/slide2.xml":  "<p><t>开始</t></p>",
		})),
		"sheet.xlsx": string(previewZip(t, map[string]string{
			"xl/sharedStrings.xml":     "<sst><si><t>地点</t></si></sst>",
			"xl/worksheets/sheet1.xml": "<worksheet><row><c r=\"A1\" t=\"s\"><v>0</v></c><c r=\"C1\"><v>3</v></c></row></worksheet>",
		})),
		"letter.docx": string(previewZip(t, map[string]string{
			"word/document.xml": "<document><p><t>段</t><t>落</t></p></document>",
		})),
	}
	file := filepath.Join(t.TempDir(), "test.zip")
	must(t, os.WriteFile(file, previewZip(t, files), 0600))
	ctx := context.Background()
	b, err := openBook(ctx, file, "")
	must(t, err)
	defer b.Close()
	if len(b.items) != len(files) {
		t.Fatal(len(b.items))
	}
	for id, e := range b.items {
		t.Run(e.name, func(t *testing.T) {
			d := previewData{ext: strings.TrimPrefix(filepath.Ext(e.name), ".")}
			must(t, d.load(ctx, b, id))
			l := d.Lines
			ok := false
			switch d.ext {
			case "md":
				ok = len(l) == 3 && l[0].Kind == "section" && l[1].Kind == "head" && l[2].Right == "16:00"
			case "csv":
				ok = len(l) == 2 && l[1].Right == "two,2"
			case "json":
				ok = len(l) == 3 && l[1].Text == "  \"id\": 2"
			case "txt":
				ok = len(l) == 1 && l[0].Text == "中文"
			case "docx":
				ok = d.Kind == "image" && d.Pages == 1 && strings.Contains(d.readContent(), "段落")
			case "pptx":
				ok = len(l) == 4 && l[1].Text == "开始" && l[3].Text == "末尾"
			case "xlsx":
				// The bitmap and selectable rows share one workbook parse, including gaps.
				ok = d.Kind == "image" && d.Pages == 1 && d.readable() && strings.Contains(d.readContent(), "地点\t\t3")
			}
			if !ok {
				t.Errorf("unexpected preview: %#v", d.preview)
			}
		})
	}
}

func TestPreviewSelection(t *testing.T) {
	a := demoBook(t, "a.md", "b.txt")
	a.act(command{Op: "select", Index: 0})
	a.act(command{Op: "select", Index: 1})
	waitView(t, a, func() bool { return a.v.Preview.Kind == "content" })
	if p := a.v.Preview; p.Title != "b.txt" || len(p.Lines) != 1 || p.Lines[0].Text != "b.txt" {
		t.Fatal(p)
	}
	a.act(command{Op: "select", Index: 0})
	a.act(command{Op: "pref", Text: "preview"})
	if a.peek.data != nil || a.v.Preview.Kind != "" {
		t.Fatal("hidden preview still active")
	}
	a.act(command{Op: "pref", Text: "preview"})
	waitView(t, a, func() bool { return a.v.Preview.Kind == "content" })
	if p := a.v.Preview; p.Title != "a.md" {
		t.Fatal(p)
	}
}
