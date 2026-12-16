package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"path"
	"strconv"
	"strings"

	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"
)

const maxVector = 8 << 20

var errSVG = errors.New("SVG 格式或尺寸无效")

func isVector(name string) bool {
	return oneOf(strings.ToLower(path.Ext(name)), ".svg .svgz")
}

func svgLength(s string) float64 {
	s = strings.ToLower(strings.TrimSpace(s))
	unit := 1.0
	if len(s) > 2 {
		if k, ok := map[string]float64{"px": 1, "mm": 96 / 25.4, "cm": 96 / 2.54, "in": 96, "pt": 96 / 72.0, "pc": 16}[s[len(s)-2:]]; ok {
			unit = k
			s = strings.TrimSpace(s[:len(s)-2])
		}
	}
	n, err := strconv.ParseFloat(s, 64)
	if err != nil || !(n > 0 && n <= 1e7) {
		return 0
	}
	return n * unit
}

func svgBounds(el *xml.StartElement) (float64, float64) {
	var w, h, vw, vh float64
	var kept []xml.Attr
	for _, a := range el.Attr {
		switch a.Name.Local {
		case "width":
			w = svgLength(a.Value)
			continue
		case "height":
			h = svgLength(a.Value)
			continue
		case "viewBox":
			v := strings.Fields(strings.ReplaceAll(a.Value, ",", " "))
			if len(v) == 4 {
				vw = svgLength(v[2])
				vh = svgLength(v[3])
			}
		}
		kept = append(kept, a)
	}
	if vw > 0 && vh > 0 {
		if w == 0 && h == 0 {
			w, h = vw, vh
		}
		if w == 0 {
			w = h * vw / vh
		}
		if h == 0 {
			h = w * vh / vw
		}
	} else {
		if w == 0 {
			w = 300
		}
		if h == 0 {
			h = 150
		}
		kept = append(kept, xml.Attr{Name: xml.Name{Local: "viewBox"}, Value: fmt.Sprintf("0 0 %g %g", w, h)})
	}
	el.Attr = append(kept, xml.Attr{Name: xml.Name{Local: "width"}, Value: fmt.Sprint(w)}, xml.Attr{Name: xml.Name{Local: "height"}, Value: fmt.Sprint(h)})
	return w, h
}

// LunaSVG accepts filenames in <image>. Only embedded raster data with
// bounded dimensions may reach the decoder. Never fetch an external file.
func svgRaster(value string) bool {
	typ, b64, ok := strings.Cut(value, ",")
	if !ok || !oneOf(strings.ToLower(typ), "data:image/png;base64 data:image/jpeg;base64 data:image/gif;base64") {
		return false
	}
	cfg, _, err := image.DecodeConfig(base64.NewDecoder(base64.StdEncoding, strings.NewReader(b64)))
	return err == nil && cfg.Width > 0 && cfg.Height > 0 && int64(cfg.Width)*int64(cfg.Height) <= 12_000_000
}

func svgDocument(ctx context.Context, raw []byte) ([]byte, int, int, error) {
	if len(raw) > maxVector {
		return nil, 0, 0, errSVG
	}
	if bytes.HasPrefix(raw, []byte{31, 139}) {
		r, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, 0, 0, err
		}
		defer r.Close()
		raw, err = io.ReadAll(io.LimitReader(cancelReader{ctx, r}, maxVector+1))
		if err != nil || len(raw) > maxVector {
			return nil, 0, 0, errSVG
		}
	}
	dec := xml.NewDecoder(bytes.NewReader(raw))
	var out bytes.Buffer
	enc := xml.NewEncoder(&out)
	var w, h float64
	depth, nodes, skip := 0, 0, 0
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil || ctx.Err() != nil || out.Len() > maxVector {
			return nil, 0, 0, errSVG
		}
		switch el := tok.(type) {
		case xml.StartElement:
			if skip > 0 {
				skip++
				continue
			}
			if depth == 0 && (el.Name.Local != "svg" || nodes != 0) {
				return nil, 0, 0, errSVG
			}
			if oneOf(strings.ToLower(el.Name.Local), "script foreignobject iframe audio video animate animatemotion animatetransform set discard metadata") || el.Name.Space != "" && el.Name.Space != "http://www.w3.org/2000/svg" {
				skip = 1
				continue
			}
			depth++
			nodes++
			if depth > 192 || nodes > 100000 {
				return nil, 0, 0, errSVG
			}
			el.Name.Space = ""
			attrs := el.Attr[:0]
			for _, a := range el.Attr {
				key := strings.ToLower(a.Name.Local)
				if strings.HasPrefix(key, "on") || key == "xmlns" || a.Name.Space != "" && a.Name.Space != "http://www.w3.org/1999/xlink" {
					continue
				}
				if key == "href" || key == "src" {
					if strings.EqualFold(el.Name.Local, "image") {
						if !svgRaster(a.Value) {
							continue
						}
					} else if !strings.HasPrefix(a.Value, "#") {
						continue
					}
				}
				a.Name.Space = ""
				attrs = append(attrs, a)
			}
			el.Attr = attrs
			if depth == 1 {
				el.Attr = append(el.Attr, xml.Attr{Name: xml.Name{Local: "xmlns"}, Value: "http://www.w3.org/2000/svg"})
				w, h = svgBounds(&el)
			}
			tok = el
		case xml.EndElement:
			if skip > 0 {
				skip--
				continue
			}
			depth--
			el.Name.Space = ""
			tok = el
		case xml.CharData:
			if skip > 0 || depth == 0 {
				continue
			}
		default:
			continue
		}
		if enc.EncodeToken(tok) != nil {
			return nil, 0, 0, errSVG
		}
	}
	if enc.Flush() != nil || depth != 0 || out.Len() > maxVector || !(w > 0 && h > 0 && w <= 1e7 && h <= 1e7) {
		return nil, 0, 0, errSVG
	}
	scale := 1920 / math.Max(w, h)
	return out.Bytes(), max(1, int(math.Round(w*scale))), max(1, int(math.Round(h*scale))), nil
}

func vectorFrame(ctx context.Context, raw []byte, small bool) (f *frame, err error) {
	defer func() {
		if recover() != nil {
			f = nil
			err = errSVG
		}
	}()
	doc, w, h, err := svgDocument(ctx, raw)
	if err != nil {
		return nil, err
	}
	// The portable UI can rasterize at the actual zoom level in an <img>.
	if !useBGRA && (!small || len(doc) <= 256<<10) {
		return &frame{w: w, h: h, vector: doc}, nil
	}
	page := 1
	if small {
		page = 2
	}
	if rendered, _ := systemPage(ctx, doc, "svg", page); rendered != nil {
		return rendered, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	// Standalone builds without Core UI still handle basic path artwork.
	if small {
		w, h = max(1, w/12), max(1, h/12)
	}
	icon, err := oksvg.ReadIconStream(bytes.NewReader(doc))
	if err != nil || icon.ViewBox.W <= 0 || icon.ViewBox.H <= 0 {
		return nil, errSVG
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	icon.SetTarget(0, 0, float64(w), float64(h))
	icon.Draw(rasterx.NewDasher(w, h, rasterx.NewScannerGV(w, h, img, img.Bounds())), 1)
	return takeDecodedPreview(img), nil
}
