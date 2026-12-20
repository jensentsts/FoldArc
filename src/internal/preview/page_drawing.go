package preview

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
)

// Drawing is the display list consumed by the native page painter. The same
// layout can also render into a bitmap for callers without a paint device.
type Drawing struct {
	Width  int     `json:"w"`
	Height int     `json:"h"`
	Ops    [][]any `json:"ops"`
	budget int
}

func (d *Document) PageDrawing(ctx context.Context, n int) (*Drawing, error) {
	if n < 1 || n > d.Pages || d.read == nil {
		return nil, noPage
	}
	p, err := d.read(ctx, n, func(w, h int) *paper {
		return &paper{Rect: image.Rect(0, 0, w, h), commands: &Drawing{Width: w, Height: h, budget: 4 << 20}}
	})
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	out := p.commands
	if out.budget < 0 || out.Width < 1 || out.Height < 1 || out.Width > 2048 || out.Height > 2048 {
		return nil, errors.New("page exceeds drawing budget")
	}
	return out, nil
}

func (d *Drawing) add(bytes int, op ...any) {
	if d.budget < bytes+64 || len(d.Ops) >= 12000 {
		d.budget = -1
		return
	}
	d.budget -= bytes + 64
	d.Ops = append(d.Ops, op)
}
func bounds(r image.Rectangle) [4]int { return [4]int{r.Min.X, r.Min.Y, r.Max.X, r.Max.Y} }
func rgbCode(c color.RGBA) int        { return int(c.R) | int(c.G)<<8 | int(c.B)<<16 }
func (p *paper) fill(r image.Rectangle, c color.RGBA) {
	if p.commands != nil {
		p.commands.add(0, "fill", bounds(r), rgbCode(c))
		return
	}
	draw.Draw(p.RGBA, r, image.NewUniform(c), image.Point{}, draw.Src)
}
func (p *paper) line(x, y, u, v int, c color.RGBA) {
	if p.commands != nil {
		p.commands.add(0, "line", [4]int{x, y, u, v}, rgbCode(c))
		return
	}
	drawSegment(p.RGBA, x, y, u, v, c)
}
