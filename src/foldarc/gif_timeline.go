package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/draw"
	"image/gif"
	"io"
	"sort"
	"time"
)

type gifTimeline struct {
	frames         []*frame
	ends           []time.Duration
	elapsed, total time.Duration
	last           time.Time
	paused         bool
	displayed      int
}

// Count image descriptors before DecodeAll can allocate expanded frames.
func gifBudget(p []byte) bool {
	if len(p) < 13 {
		return false
	}
	u := func(i int) int64 { return int64(binary.LittleEndian.Uint16(p[i:])) }
	area := u(6) * u(8)
	if area < 1 || area > 4096*4096 {
		return false
	}
	table := func(x byte) int {
		if x&128 == 0 {
			return 0
		}
		return 6 << uint(x&7)
	}
	count := 0
	for i := 13 + table(p[10]); i < len(p); {
		switch p[i] {
		case 0x3b:
			return count > 1
		case 0x21:
			i += 2
		case 0x2c:
			if i+10 > len(p) {
				return false
			}
			count++
			if count > 600 || area*int64(count) > 24000000 || u(i+5)*u(i+7) > area {
				return false
			}
			i += 11 + table(p[i+9])
		default:
			return false
		}
		for {
			if i >= len(p) {
				return false
			}
			n := int(p[i])
			i += 1 + n
			if n == 0 {
				break
			}
		}
	}
	return false
}
func readAnimation(ctx context.Context, b *book, id int) *gifTimeline {
	var raw []byte
	err := b.each(ctx, map[int]bool{id: true}, func(_ int, e entry, r io.Reader) error {
		var x error
		raw, x = io.ReadAll(io.LimitReader(cancelReader{ctx, r}, e.size))
		if x != nil {
			return x
		}
		return errFrameDone
	})
	if err != errFrameDone {
		return nil
	}
	return buildAnimation(ctx, raw)
}
func buildAnimation(ctx context.Context, raw []byte) *gifTimeline {
	if !gifBudget(raw) {
		return nil
	}
	g, err := gif.DecodeAll(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	t := &gifTimeline{displayed: -1}
	canvas := image.NewRGBA(image.Rect(0, 0, g.Config.Width, g.Config.Height))
	for i, im := range g.Image {
		if ctx.Err() != nil {
			return nil
		}
		var saved []byte
		if g.Disposal[i] == gif.DisposalPrevious {
			saved = bytes.Clone(canvas.Pix)
		}
		draw.Draw(canvas, im.Bounds(), im, im.Bounds().Min, draw.Over)
		t.frames = append(t.frames, previewImage(canvas))
		delay := g.Delay[i]
		if delay < 2 {
			delay = 10
		}
		t.total += time.Duration(delay) * 10 * time.Millisecond
		t.ends = append(t.ends, t.total)
		switch g.Disposal[i] {
		case gif.DisposalBackground:
			draw.Draw(canvas, im.Bounds(), image.Transparent, image.Point{}, draw.Src)
		case gif.DisposalPrevious:
			copy(canvas.Pix, saved)
		}
	}
	return t
}
func (g *gifTimeline) advance(now time.Time) int {
	if !g.paused && !g.last.IsZero() {
		g.elapsed = (g.elapsed + now.Sub(g.last)) % g.total
	}
	g.last = now
	return sort.Search(len(g.ends), func(i int) bool { return g.ends[i] > g.elapsed })
}
func (g *gifTimeline) control(op string, step int) {
	switch op {
	case "playMedia":
		g.paused = !g.paused
	case "restartMedia":
		g.elapsed = 0
		g.paused = false
	case "seekMedia":
		g.elapsed = min(g.total-1, g.total*time.Duration(max(0, min(10000, step)))/10000)
	}
	g.displayed = -1
	g.last = time.Time{}
}
