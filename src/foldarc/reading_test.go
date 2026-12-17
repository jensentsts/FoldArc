package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreviewFindAndNeighbor(t *testing.T) {
	pane := readPane{text: "📄报告 AB报告"}
	for _, q := range []struct {
		forward    bool
		start, end int
		label      string
	}{{true, 2, 4, "1/2"}, {false, 7, 9, "2/2"}, {true, 2, 4, "1/2"}} {
		if a, b, count := pane.seek("报告", q.forward); a != q.start || b != q.end || count != q.label {
			t.Fatal(a, b, count)
		}
	}
	d := previewData{source: pageSet{sheets: []string{"", "", "预算", "预算", "清单"}}}
	d.Page = 3
	if d.adjacentSheet(false) != 1 || d.adjacentSheet(true) != 5 {
		t.Fatal("jumping to a region instead of a sheet")
	}
	d.Page = 5
	if d.adjacentSheet(false) != 3 || d.adjacentSheet(true) != 0 {
		t.Fatal("sheet bounds")
	}
}
func TestEmbeddedWorkbookInArchive(t *testing.T) {
	ctx := context.Background()
	sheet := previewZip(t, map[string]string{"xl/worksheets/sheet1.xml": `<worksheet><row><c r="B1"><v>580</v></c></row></worksheet>`})
	word := previewZip(t, map[string]string{
		"word/document.xml":            `<document><p><t>预算正文</t></p><p><OLEObject id="rId2"/></p></document>`,
		"word/_rels/document.xml.rels": `<Relationships><Relationship Id="rId2" Target="embeddings/Book.xlsx"/></Relationships>`,
		"word/embeddings/Book.xlsx":    string(sheet),
	})
	file := filepath.Join(t.TempDir(), "test.zip")
	must(t, os.WriteFile(file, previewZip(t, map[string]string{"letter.docx": string(word), "bad.xlsx": "this is not a spreadsheet"}), 0600))
	b, err := openBook(ctx, file, "")
	must(t, err)
	defer b.Close()
	for id, e := range b.items {
		d := previewData{ext: strings.TrimPrefix(filepath.Ext(e.name), ".")}
		d.options.DisableSystemPreview = true
		err = d.load(ctx, b, id)
		if e.name == "bad.xlsx" {
			if err == nil || d.Kind == "text" || d.readable() {
				t.Fatal("invalid book shown as plain text")
			}
			continue
		}
		must(t, err)
		text := d.readContent()
		if d.Pages != 2 || d.adjacentSheet(true) != 2 || !strings.Contains(text, "预算正文") || !strings.Contains(text, "580") {
			t.Fatal(text, d.Pages)
		}
		if f, err := d.source.read(ctx, 2); f == nil || err != nil {
			t.Fatal(err)
		}
	}
}
