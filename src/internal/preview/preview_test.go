package preview

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	"testing"
)

func container(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, data := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func nonBlank(t *testing.T, img image.Image) {
	t.Helper()
	if img == nil || img.Bounds().Empty() || img.Bounds().Dx() > 2048 || img.Bounds().Dy() > 2048 {
		t.Fatal("invalid render dimensions")
	}
	b := img.Bounds()
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if r < 60000 || g < 60000 || b < 60000 {
				return
			}
		}
	}
	t.Fatal("blank page")
}
func TestOfficePages(t *testing.T) {
	ctx := context.Background()
	slide := func(fill string) string {
		return "<p:sld><p:sp><a:xfrm><a:off x=\"0\" y=\"0\"/><a:ext cx=\"12192000\" cy=\"6858000\"/></a:xfrm><a:solidFill><a:srgbClr val=\"" + fill + "\"/></a:solidFill><a:t>sample</a:t></p:sp></p:sld>"
	}
	data := container(t, map[string]string{
		"ppt/presentation.xml":            "<p><sldId r:id=\"r2\"/><sldId r:id=\"r1\"/></p>",
		"ppt/_rels/presentation.xml.rels": "<Relationships><Relationship Id=\"r1\" Target=\"slides/slide1.xml\"/><Relationship Id=\"r2\" Target=\"slides/slide2.xml\"/></Relationships>",
		"ppt/slides/slide1.xml":           slide("ff0000"), "ppt/slides/slide2.xml": slide("0000ff"),
	})
	d := Open(ctx, "pptx", data)
	if d == nil || d.Pages != 2 {
		t.Fatal("missing slides")
	}
	for i := 1; i <= 2; i++ {
		img, err := d.Page(ctx, i)
		if err != nil {
			t.Fatal(err)
		}
		nonBlank(t, img)
		commands, err := d.PageDrawing(ctx, i)
		if err != nil || commands.Width != img.Bounds().Dx() || commands.Height != img.Bounds().Dy() || len(commands.Ops) == 0 {
			t.Fatal("invalid slide commands", err)
		}
		r, _, b, _ := img.At(200, 200).RGBA()
		if (b > r) != (i == 1) {
			t.Fatal("slide order or color lost", r, b)
		}
	}
	for _, i := range []int{0, 3} {
		if _, err := d.Page(ctx, i); err == nil {
			t.Fatal("page outside range")
		}
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := d.PageDrawing(cancelCtx, 1); err == nil {
		t.Fatal("cancelled drawing")
	}
	if _, err := d.Page(cancelCtx, 1); err == nil {
		t.Fatal("ignored cancellation")
	}
	sheet := "<sheet><row r=\"1\"><c r=\"A1\"><v>First</v></c><c r=\"Z1\"><v>Last</v></c></row><row r=\"101\"><c r=\"A101\"><v>Next</v></c></row></sheet>"
	d = Open(ctx, "xlsx", container(t, map[string]string{"xl/worksheets/sheet1.xml": sheet, "xl/worksheets/sheet2.xml": sheet}))
	if d == nil || d.Pages != 6 || letters(26) != "AA" {
		t.Fatal("spreadsheet ranges")
	}
	if d.Note != "" || len(d.SheetNames) != 6 || d.SheetNames[2] != "Sheet 1" || d.SheetNames[3] != "Sheet 2" {
		t.Fatal("worksheet metadata must follow each region")
	}
	for _, i := range []int{1, 3, 6} {
		img, err := d.Page(ctx, i)
		if err != nil {
			t.Fatal(err)
		}
		if img.Bounds().Dx() != 984 || img.Bounds().Dy() != 989 || img.At(0, 0) != img.At(4, 4) {
			t.Fatal("unexpected worksheet inset")
		}
		r, g, b, _ := img.At(0, 0).RGBA()
		if r>>8 != 234 || g>>8 != 242 || b>>8 != 250 {
			t.Fatal("header must begin at pixel zero")
		}
		nonBlank(t, img)
	}
	diagram := "<Page><Shape><Cell N=\"PinX\" V=\"2\"/><Cell N=\"PinY\" V=\"4\"/><Cell N=\"Width\" V=\"3\"/><Cell N=\"Height\" V=\"1\"/><Text>Start</Text></Shape></Page>"
	d = Open(ctx, "vsdx", container(t, map[string]string{"visio/pages/page1.xml": diagram, "visio/pages/page2.xml": diagram}))
	if d == nil || d.Pages != 2 {
		t.Fatal("missing visio pages")
	}
	img, err := d.Page(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	nonBlank(t, img)
}
func TestDrawings(t *testing.T) {
	for ext, data := range map[string]string{"dxf": "0\nCIRCLE\n10\n5\n20\n6\n40\n3\n0\nEOF\n", "kicad_pcb": "(kicad_pcb (segment (start 2 4) (end 55 20) (width 0.5)))", "gbr": "X120Y200D02*X300Y400D01*", "kicad_sch": "(wire (pts (xy 4 5) (xy 8 12)))"} {
		d := Open(context.Background(), ext, []byte(data))
		if d == nil {
			t.Fatal(ext)
		}
		nonBlank(t, d.Image)
	}
	if Open(context.Background(), "dwg", []byte("invalid")) != nil {
		t.Fatal("invented a preview")
	}
}
