package preview

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"math"
	"regexp"
	"strconv"
	"strings"
)

const EngineeringExtensions = "dxf dwg dwf kicad_pcb kicad_sch pcb sch ger gbr gbl gtl gto gbo gbs gts gm1 gko brd step stp stl"

type stroke struct {
	x, y, u, v float64
	ink        color.RGBA
}
type sketch []stroke

var inkBlue = color.RGBA{44, 119, 182, 255}
var inkCopper = color.RGBA{198, 92, 42, 255}
var inkEdge = color.RGBA{34, 145, 123, 255}

func decimal(s string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if math.Abs(v) > 1e12 || math.IsNaN(v) {
		return 0
	}
	return v
}
func (s *sketch) line(x, y, u, v float64, c color.RGBA) {
	if len(*s) < 65000 {
		*s = append(*s, stroke{x, y, u, v, c})
	}
}
func (s *sketch) arc(x, y, r, start, end float64, c color.RGBA) {
	if r <= 0 {
		return
	}
	if end <= start {
		end += 360
	}
	u, v := x+r*math.Cos(start*math.Pi/180), y+r*math.Sin(start*math.Pi/180)
	for i := 1; i <= 64; i++ {
		a := (start + (end-start)*float64(i)/64) * math.Pi / 180
		xx, yy := x+r*math.Cos(a), y+r*math.Sin(a)
		s.line(u, v, xx, yy, c)
		u, v = xx, yy
	}
}

// Each input is capped independently of its declared size or coordinates.
func dxfSketch(raw []byte) sketch {
	var s sketch
	var kind string
	var xy [100]float64
	var points [][2]float64
	finish := func() {
		switch kind {
		case "LINE":
			s.line(xy[10], xy[20], xy[11], xy[21], inkBlue)
		case "CIRCLE":
			s.arc(xy[10], xy[20], xy[40], 0, 360, inkBlue)
		case "ARC":
			s.arc(xy[10], xy[20], xy[40], xy[50], xy[51], inkBlue)
		case "LWPOLYLINE":
			if len(points) > 1 && int(xy[70])&1 != 0 {
				points = append(points, points[0])
			}
			for i := 1; i < len(points); i++ {
				a, b := points[i-1], points[i]
				s.line(a[0], a[1], b[0], b[1], inkBlue)
			}
		}
	}
	for len(raw) > 0 && len(s) < 65000 {
		a, rest, ok := bytes.Cut(raw, []byte("\n"))
		if !ok {
			break
		}
		b, rest, _ := bytes.Cut(rest, []byte("\n"))
		raw = rest
		id, err := strconv.Atoi(strings.TrimSpace(string(a)))
		if err != nil {
			continue
		}
		if id == 0 {
			finish()
			kind = strings.TrimSpace(string(b))
			xy = [100]float64{}
			points = nil
		} else if id > 0 && id < len(xy) {
			xy[id] = decimal(string(b))
			if id == 20 && kind == "LWPOLYLINE" && len(points) < 65000 {
				points = append(points, [2]float64{xy[10], xy[20]})
			}
		}
	}
	finish()
	return s
}

var tracks = regexp.MustCompile(`(?s)\((segment|gr_line|gr_rect|wire)\s+\((?:start|pts\s+\(xy)\s+([0-9.+-]+)\s+([0-9.+-]+)\)\s*\((?:end|xy)\s+([0-9.+-]+)\s+([0-9.+-]+)\)`)
var vias = regexp.MustCompile(`\(via\s+\(at\s+([0-9.+-]+)\s+([0-9.+-]+)\)`)
var gerber = regexp.MustCompile(`(?:X([+-]?[0-9.]+))?(?:Y([+-]?[0-9.]+))?D0?([123])\*`)

func boardSketch(ext string, raw []byte) sketch {
	var s sketch
	if strings.HasPrefix(ext, "kicad_") {
		for _, m := range tracks.FindAllStringSubmatch(string(raw), 30000) {
			x, y, u, v := decimal(m[2]), -decimal(m[3]), decimal(m[4]), -decimal(m[5])
			switch m[1] {
			case "gr_rect":
				s.line(x, y, x, v, inkEdge)
				s.line(x, v, u, v, inkEdge)
				s.line(u, v, u, y, inkEdge)
				s.line(u, y, x, y, inkEdge)
			case "gr_line":
				s.line(x, y, u, v, inkEdge)
			default:
				s.line(x, y, u, v, inkCopper)
			}
		}
		for _, m := range vias.FindAllStringSubmatch(string(raw), 1000) {
			s.arc(decimal(m[1]), -decimal(m[2]), .3, 0, 360, inkBlue)
		}
	} else if oneOf(ext, "ger gbr gbl gtl gto gbo gbs gts gm1 gko") {
		var x, y float64
		for _, m := range gerber.FindAllStringSubmatch(string(raw), 50000) {
			u, v := x, y
			if m[1] != "" {
				u = decimal(m[1])
			}
			if m[2] != "" {
				v = decimal(m[2])
			}
			if m[3] == "1" || m[3] == "3" {
				if m[3] == "3" {
					x, y = u, v
				}
				s.line(x, y, u, v, inkCopper)
			}
			x, y = u, v
		}
	}
	return s
}
func drawSegment(img *image.RGBA, x, y, u, v int, c color.RGBA) int {
	x = min(img.Rect.Max.X, max(0, x))
	u = min(img.Rect.Max.X, max(0, u))
	y = min(img.Rect.Max.Y, max(0, y))
	v = min(img.Rect.Max.Y, max(0, v))
	n := max(1, x-u, u-x, y-v, v-y)
	for i := 0; i <= n; i++ {
		a, b := x+(u-x)*i/n, y+(v-y)*i/n
		img.SetRGBA(a, b, c)
		img.SetRGBA(a+1, b, c)
		img.SetRGBA(a, b+1, c)
	}
	return n
}
func (d *Document) drawing(ctx context.Context, raw []byte) bool {
	if ctx.Err() != nil || len(raw) > 12<<20 {
		return false
	}
	var s sketch
	if d.ext == "dxf" {
		s = dxfSketch(raw)
	} else {
		s = boardSketch(d.ext, raw)
	}
	if len(s) == 0 {
		return false
	}
	x, y, u, v := s[0].x, s[0].y, s[0].x, s[0].y
	for _, l := range s {
		x = min(x, l.x, l.u)
		y = min(y, l.y, l.v)
		u = max(u, l.x, l.u)
		v = max(v, l.y, l.v)
	}
	if u == x && v == y {
		return false
	}
	scale := 1680 / max(u-x, v-y)
	w, h := max(220, 80+int((u-x)*scale)), max(220, 80+int((v-y)*scale))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	X := func(a float64) int { return w/2 + int((a-(u+x)/2)*scale) }
	Y := func(a float64) int { return h/2 - int((a-(v+y)/2)*scale) }
	budget := 8000000
	for _, l := range s {
		if budget < 0 || ctx.Err() != nil {
			break
		}
		budget -= drawSegment(img, X(l.x), Y(l.y), X(l.u), Y(l.v), l.ink)
	}
	d.Image = img
	d.Note = "简图 · 部分图层与标注已省略"
	return true
}
