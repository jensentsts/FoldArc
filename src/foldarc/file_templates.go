package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

// Choose content by the final extension, including when the user typed a
// filename in Other file. No application, template on disk or network needed.
func newFileContents(name string) ([]byte, error) {
	switch ext := strings.ToLower(filepath.Ext(name)); ext {
	case ".zip":
		return emptyZip(), nil
	case ".json":
		return []byte("{}\n"), nil
	case ".html", ".htm":
		return []byte("<!doctype html>\n<html>\n<head>\n  <meta charset=\"utf-8\">\n  <title></title>\n</head>\n<body>\n\n</body>\n</html>\n"), nil
	case ".docx", ".xlsx", ".pptx":
		return blankOffice(ext)
	default:
		return nil, nil
	}
}

// Parts are internal constants. Relationships are relative to the part which
// owns them, in rId order. Nothing in the document comes from a user path.
type officePart struct {
	name, kind, body string
	links            []string
}

const officeNS = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
const packageNS = "http://schemas.openxmlformats.org/package/2006/"
const xmlHeader = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`

func blankOffice(ext string) ([]byte, error) {
	var parts []officePart
	switch ext {
	case ".docx":
		parts = []officePart{{"word/document.xml", "wordprocessingml.document.main", `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p/><w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:body></w:document>`, nil}}
	case ".xlsx":
		const x = `xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"`
		parts = []officePart{
			{"xl/workbook.xml", "spreadsheetml.sheet.main", `<workbook ` + x + ` xmlns:r="` + officeNS + `"><sheets><sheet name="Sheet1" sheetId="1" r:id="rId1"/></sheets></workbook>`, []string{"worksheet worksheets/sheet1.xml"}},
			{"xl/worksheets/sheet1.xml", "spreadsheetml.worksheet", `<worksheet ` + x + `><sheetData/></worksheet>`, nil},
		}
	case ".pptx":
		parts = blankSlides()
	default:
		return nil, fmt.Errorf("unsupported office format %q", ext)
	}
	var data bytes.Buffer
	w := zip.NewWriter(&data)
	write := func(name, body string) error {
		f, err := w.Create(name)
		if err == nil {
			_, err = f.Write([]byte(xmlHeader + body))
		}
		return err
	}
	var types strings.Builder
	types.WriteString(`<Types xmlns="` + packageNS + `content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/>`)
	for _, part := range parts {
		fmt.Fprintf(&types, `<Override PartName="/%s" ContentType="application/vnd.openxmlformats-officedocument.%s+xml"/>`, part.name, part.kind)
		if err := write(part.name, part.body); err != nil {
			return nil, err
		}
		if len(part.links) > 0 {
			file := path.Join(path.Dir(part.name), "_rels", path.Base(part.name)+".rels")
			if err := write(file, officeLinks(part.links...)); err != nil {
				return nil, err
			}
		}
	}
	if err := write("_rels/.rels", officeLinks("officeDocument "+parts[0].name)); err != nil {
		return nil, err
	}
	if err := write("[Content_Types].xml", types.String()+"</Types>"); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return data.Bytes(), nil
}

func officeLinks(links ...string) string {
	var rels strings.Builder
	rels.WriteString(`<Relationships xmlns="` + packageNS + `relationships">`)
	for i, link := range links {
		kind, target, _ := strings.Cut(link, " ")
		fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="%s/%s" Target="%s"/>`, i+1, officeNS, kind, target)
	}
	return rels.String() + "</Relationships>"
}

func blankSlides() []officePart {
	const ns = `xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="` + officeNS + `"`
	const canvas = `<p:cSld><p:spTree><p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr/></p:spTree></p:cSld>`
	const colors = `<p:clrMap bg1="lt1" tx1="dk1" bg2="lt2" tx2="dk2" accent1="accent1" accent2="accent2" accent3="accent3" accent4="accent4" accent5="accent5" accent6="accent6" hlink="hlink" folHlink="folHlink"/>`
	const inherit = `<p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr>`
	return []officePart{
		{"ppt/presentation.xml", "presentationml.presentation.main", `<p:presentation ` + ns + `>
<p:sldMasterIdLst><p:sldMasterId id="2147483648" r:id="rId1"/></p:sldMasterIdLst>
<p:sldIdLst><p:sldId id="256" r:id="rId2"/></p:sldIdLst>
<p:sldSz cx="12192000" cy="6858000" type="screen16x9"/><p:notesSz cx="6858000" cy="9144000"/>
</p:presentation>`, []string{"slideMaster slideMasters/slideMaster1.xml", "slide slides/slide1.xml", "theme theme/theme1.xml"}},
		{"ppt/slides/slide1.xml", "presentationml.slide", `<p:sld ` + ns + `>` + canvas + inherit + `</p:sld>`, []string{"slideLayout ../slideLayouts/slideLayout1.xml"}},
		{"ppt/slideLayouts/slideLayout1.xml", "presentationml.slideLayout", `<p:sldLayout ` + ns + ` type="blank" preserve="1">` + canvas + inherit + `</p:sldLayout>`, []string{"slideMaster ../slideMasters/slideMaster1.xml"}},
		{"ppt/slideMasters/slideMaster1.xml", "presentationml.slideMaster", `<p:sldMaster ` + ns + `>` + canvas + colors + `<p:sldLayoutIdLst><p:sldLayoutId id="2147483649" r:id="rId1"/></p:sldLayoutIdLst></p:sldMaster>`, []string{"slideLayout ../slideLayouts/slideLayout1.xml", "theme ../theme/theme1.xml"}},
		{"ppt/theme/theme1.xml", "theme", slideTheme(), nil},
	}
}

func slideTheme() string {
	const fill = `<a:solidFill><a:schemeClr val="phClr"/></a:solidFill>`
	const face = `<a:latin typeface="Calibri"/><a:ea typeface=""/><a:cs typeface=""/>`
	return `<a:theme xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" name="FoldArc"><a:themeElements>
<a:clrScheme name="FoldArc">
<a:dk1><a:srgbClr val="000000"/></a:dk1><a:lt1><a:srgbClr val="FFFFFF"/></a:lt1>
<a:dk2><a:srgbClr val="243041"/></a:dk2><a:lt2><a:srgbClr val="EEF2F6"/></a:lt2>
<a:accent1><a:srgbClr val="2864CE"/></a:accent1><a:accent2><a:srgbClr val="D65A30"/></a:accent2>
<a:accent3><a:srgbClr val="00866E"/></a:accent3><a:accent4><a:srgbClr val="7550BE"/></a:accent4>
<a:accent5><a:srgbClr val="218EAB"/></a:accent5><a:accent6><a:srgbClr val="EFA51B"/></a:accent6>
<a:hlink><a:srgbClr val="1854B5"/></a:hlink><a:folHlink><a:srgbClr val="694597"/></a:folHlink></a:clrScheme>
<a:fontScheme name="FoldArc"><a:majorFont>` + face + `</a:majorFont><a:minorFont>` + face + `</a:minorFont></a:fontScheme>
<a:fmtScheme name="FoldArc"><a:fillStyleLst>` + strings.Repeat(fill, 3) + `</a:fillStyleLst><a:lnStyleLst>` +
		strings.Repeat(`<a:ln w="12700">`+fill+`</a:ln>`, 3) + `</a:lnStyleLst><a:effectStyleLst>` +
		strings.Repeat(`<a:effectStyle><a:effectLst/></a:effectStyle>`, 3) + `</a:effectStyleLst><a:bgFillStyleLst>` + strings.Repeat(fill, 3) + `</a:bgFillStyleLst></a:fmtScheme>
</a:themeElements></a:theme>`
}
