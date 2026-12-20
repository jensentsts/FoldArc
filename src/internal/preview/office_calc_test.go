package preview

import (
	"context"
	"image/color"
	"strings"
	"testing"
)

func TestOfficePlotPixels(t *testing.T) {
	const sample = `<chart><TYPE><ser><val><numLit><pt idx="0"><v>1</v></pt><pt idx="1"><v>1</v></pt></numLit></val></ser><ser><val><numLit><pt idx="0"><v>-1</v></pt></numLit></val></ser></TYPE></chart>`
	for _, kind := range []string{"lineChart", "barChart"} {
		p := sheetPaper(480, 268)
		p.cachedChart(p.Rect, []byte(strings.ReplaceAll(sample, "TYPE", kind)))
		p.finish()
		if kind == "lineChart" {
			if p.RGBAAt(270, 38) != inkBlue {
				t.Fatal("missing line segment")
			}
		} else if p.RGBAAt(130, 88) != inkBlue || p.RGBAAt(210, 188) != (color.RGBA{31, 148, 124, 255}) {
			t.Fatal("missing grouped positive/negative bars")
		}
	}
}

func TestOfficeChartAndBreaks(t *testing.T) {
	rows := chartRows([]byte(`<chart><barChart><ser><tx><v>售电</v></tx><cat><strLit><pt idx="0"><v>甲</v></pt><pt idx="2"><v>丙</v></pt></strLit></cat><val><numLit><pt idx="2"><v>-4</v></pt></numLit></val></ser><ser><val><numLit><pt idx="0"><v>7</v></pt><pt idx="1"><v>NaN</v></pt></numLit></val></ser></barChart></chart>`))
	if len(rows) != 2 || rows[0].n != 7 || rows[1].label != "售电 · 丙" || rows[1].n != -4 {
		t.Fatal(rows)
	}
	doc := Open(context.Background(), "docx", container(t, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>甲</w:t><w:br w:type="page"/><w:t>乙</w:t></w:r></w:p><w:p><w:pPr><w:pageBreakBefore/></w:pPr><w:r><w:t>丙</w:t></w:r></w:p><w:p><w:pPr><w:pageBreakBefore w:val="0"/></w:pPr><w:r><w:t>丁</w:t><w:br w:type="page"/></w:r></w:p></w:body></w:document>`}))
	if doc == nil || doc.Pages != 3 || doc.ReadingText == nil || !strings.Contains(doc.ReadingText(), "丁") {
		t.Fatal("page breaks")
	}
}

func TestOfficeNestedWorkbook(t *testing.T) {
	data := container(t, map[string]string{
		"_rels/.rels":                `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`,
		"[Content_Types].xml":        `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/></Types>`,
		"xl/workbook.xml":            `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="预算" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/worksheets/sheet1.xml":   `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="1"><c r="A1"><v>100</v></c><c r="B1"><v>200</v></c><c r="C1"><f>AVERAGE(A1:B1)*2+7</f></c><c r="D1"><f>A1+B1</f><v>444</v></c></row></sheetData></worksheet>`,
	})
	sheet := Open(context.Background(), "xlsx", data)
	if sheet == nil || sheet.ReadingText == nil {
		t.Fatal("missing standalone workbook")
	}
	if text := sheet.ReadingText(); !strings.Contains(text, "307") || !strings.Contains(text, "444") {
		t.Fatal("standalone workbook", text)
	}
	doc := Open(context.Background(), "docx", container(t, map[string]string{
		"word/document.xml":            `<document><body><p><t>说明</t><OLEObject id="skip"/><OLEObject id="local"/><OLEObject id="local"/><OLEObject id="second"/></p></body></document>`,
		"word/_rels/document.xml.rels": `<Relationships><Relationship Id="skip" TargetMode="External" Target="https://example.invalid/skip.xlsx"/><Relationship Id="local" Target="embeddings/data.xlsx"/><Relationship Id="second" Target="embeddings/b.xlsx"/></Relationships>`,
		"word/embeddings/data.xlsx":    string(data), "word/embeddings/b.xlsx": string(data),
	}))
	if doc == nil || doc.Pages != 3 || doc.ReadingText == nil {
		t.Fatal("embedded workbook")
	}
	text := doc.ReadingText()
	if strings.Count(text, "307") != 2 || !strings.Contains(text, "工作簿2") || !strings.Contains(text, "444") {
		t.Fatal(text)
	}
}

func TestOfficePreviewArithmetic(t *testing.T) {
	m := map[cellAt]float64{{0, 0}: 2, {0, 1}: 3}
	for s, want := range map[string]float64{"SUM(A1:$A$2)": 5, "A1*A2": 6, "(A1+A2)*20%": 1, "AVERAGE(A1:A2)+MAX(A1:A2)*2": 8.5, "COUNT(A1:A2)-MIN(A1:A2)": 0, "-A2+8/2/2": -1} {
		if n, ok := previewCalc(s, m); !ok || n != want {
			t.Fatal(s, n)
		}
	}
	mixed := map[cellAt]float64{{0, 0}: 1e16, {0, 1}: 1, {0, 2}: -1e16}
	if v, ok := previewCalc("SUM(A1:A3)", mixed); !ok || v != 1 {
		t.Fatal("cancellation", v)
	}
	for _, s := range []string{"1234567890123456+2", "A1/0", "SUM(A1:A999999)", "A1+B1", "LINK()", "A1/(A2-3)", "(A1+2", "Sheet2!A1", "MAX(A1:A3)"} {
		if _, ok := previewCalc(s, m); ok {
			t.Fatal(s)
		}
	}
}

func TestOfficeWordRowsAfterPageBreak(t *testing.T) {
	data := container(t, map[string]string{"word/document.xml": `<w:document xmlns:w="urn:word"><w:p><w:t>说明</w:t><w:br w:type="page"/></w:p><w:tbl><w:tr><w:tc><w:p><w:t>项目</w:t></w:p></w:tc><w:tc><w:p><w:t>金额</w:t></w:p></w:tc></w:tr><w:tr><w:tc><w:p><w:t>合计</w:t></w:p></w:tc><w:tc><w:p><w:t>2300</w:t></w:p></w:tc></w:tr></w:tbl><w:p><w:t>结束</w:t></w:p></w:document>`})
	doc := Open(context.Background(), "docx", data)
	if doc == nil || doc.Pages != 2 || !strings.Contains(doc.ReadingText(), "项目\t金额\r\n合计\t2300\r\n结束") {
		t.Fatal("word rows lost their columns or paragraph order")
	}
	ctx := context.Background()
	commands, err := doc.PageDrawing(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	var text []string
	for _, op := range commands.Ops {
		if op[0] == "text" {
			text = append(text, op[5].(string))
		}
	}
	if strings.Join(text, " ") != "项目 金额 合计 2300 结束" {
		t.Fatal("missing native text", text)
	}
	p, err := doc.Page(ctx, 2)
	if err == nil && (p.Bounds().Dx() != commands.Width || p.Bounds().Dy() != commands.Height) {
		t.Fatal("different page sizes")
	}
	if err != nil || p.At(492, 55) != gridInk {
		t.Fatal("missing column boundary", err)
	}
}
