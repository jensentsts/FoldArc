package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"io"
	"slices"
	"time"

	"golang.org/x/image/draw"
)

// Keep a bounded set of Core UI assets even when paging through
// thousands of photos. Only the UI thread owns the map and registers PNGs.
const thumbnailSlots = 256

type tileImage struct {
	key  string
	data []byte
}
type tileState struct {
	resume time.Time
	book   *book
	wanted []int
	items  map[int]tileImage
	next   uint64
	slots  [thumbnailSlots]int
	cancel context.CancelFunc
}

func (a *app) stopTiles() {
	t := &a.tiles
	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
	}
	t.wanted = nil
}
func (a *app) tileView(v *view) {
	t := &a.tiles
	if !v.listing() || a.cfg.Table.Mode < 2 || t.book != a.b {
		return
	}
	v.ThumbRev = t.next
	v.ThumbBusy = t.cancel != nil
	for i, r := range v.Rows {
		if thumb := t.items[r.ID].key; thumb != r.Thumb {
			v.Rows = writableSlice(v.Rows, a.v.Rows)
			v.Rows[i].Thumb = thumb
		}
	}
}

// A completed decode may be delivered while a preview is loading and
// t.wanted is empty. Protect rows from the actual model in that case.
func (a *app) trimTiles() {
	t := &a.tiles
	if len(t.items) == 0 {
		return
	}
	keep := make(map[int]bool)
	if t.book == a.b && a.v.listing() && a.cfg.Table.Mode >= 2 {
		for _, r := range a.v.Rows {
			keep[r.ID] = true
		}
	}
	before := len(t.items)
	for slot, id := range t.slots {
		if id != 0 && !keep[id-1] {
			delete(t.items, id-1)
			t.slots[slot] = 0
		}
	}
	if len(t.items) != before {
		t.next++
	}
}

func (a *app) syncTiles() {
	t := &a.tiles
	if t.book != a.b {
		a.stopTiles()
		t.book = a.b
		t.items = nil
		t.slots = [thumbnailSlots]int{}
	}
	if a.b == nil || a.cfg.Table.Mode < 2 || !a.v.listing() || a.v.Busy || a.v.Dialog != nil || a.v.Preview.Kind == "loading" {
		if t.cancel != nil {
			a.stopTiles()
		}
		return
	}
	if time.Now().Before(t.resume) {
		return
	}
	// The frame loop is hot. Reuse a stack buffer until the window changes.
	var window [thumbnailSlots]int
	want := window[:0]
	for _, r := range a.v.Rows {
		if r.Picture {
			want = append(want, r.ID)
		}
	}
	if slices.Equal(t.wanted, want) {
		return
	}
	a.stopTiles()
	t.wanted = slices.Clone(want)
	if t.items == nil {
		t.items = map[int]tileImage{}
	}
	var ids []int
	for _, id := range want {
		if _, ok := t.items[id]; !ok {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.cancel = cancel
	b := a.b
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(65 * time.Millisecond):
		}
		for len(ids) > 0 && ctx.Err() == nil {
			// Bound lock hold time for random-access books. Sequential containers
			// decode the window in one traversal, stopping at the final requested item.
			count := min(8, len(ids))
			if mediaMemory.current() != normalMemory {
				count = min(count, 2)
			}
			if b.stream != nil || b.kind == "tar" {
				count = len(ids)
			}
			batch := ids[:count]
			ids = ids[count:]
			if !a.worker.acquire(ctx) {
				return
			}
			result := b.readTiles(ctx, batch)
			a.worker.Unlock()
			last := len(ids) == 0
			select {
			case <-ctx.Done():
				return
			case a.update <- func() {
				if ctx.Err() != nil || a.b != b || t.book != b {
					return
				}
				for _, id := range batch {
					data := result[id]
					slot := int(t.next % thumbnailSlots)
					// Scrolling back or sorting can keep an older slot on screen.
					for skip := 0; skip < thumbnailSlots && t.slots[slot] != 0 && slices.Contains(t.wanted, t.slots[slot]-1); skip++ {
						t.next++
						slot = int(t.next % thumbnailSlots)
					}
					if old := t.slots[slot]; old != 0 {
						delete(t.items, old-1)
					}
					t.slots[slot] = id + 1
					t.next++
					v := tileImage{data: data}
					if len(data) > 0 {
						// Reusing a native asset name can leave old pixels in a recycled row.
						v.key = fmt.Sprintf("foldarc-tile-%d.png", t.next)
					}
					t.items[id] = v
				}
				if last {
					t.cancel = nil
					cancel()
				}
			}:
			}
		}
	}()
}
func (b *book) readTiles(ctx context.Context, ids []int) map[int][]byte {
	wanted := map[int]bool{}
	for _, id := range ids {
		if id < 0 || id >= len(b.items) {
			continue
		}
		if e := b.items[id]; e.picture && e.size > 0 && e.size <= 32<<20 {
			wanted[id] = true
		}
	}
	out := map[int][]byte{}
	if len(wanted) == 0 {
		return out
	}
	_ = b.visitPictures(ctx, wanted, func(i int, e entry, r io.Reader) error {
		raw, err := readSized(ctx, r, e.size)
		if err != nil {
			return err
		}
		if int64(len(raw)) == e.size && ctx.Err() == nil {
			out[i] = tilePNG(ctx, e.name, raw)
		}
		if len(out) == len(wanted) {
			return errFrameDone
		}
		return ctx.Err()
	})
	return out
}
func tilePNG(ctx context.Context, name string, raw []byte) (data []byte) {
	defer func() {
		if recover() != nil {
			data = nil
		}
	}()
	var im image.Image
	if isVector(name) {
		f, err := vectorFrame(ctx, raw, true)
		if err != nil {
			return nil
		}
		if f.vector != nil {
			return f.vector
		}
		if useBGRA {
			for i := 0; i < len(f.pixels); i += 4 {
				f.pixels[i], f.pixels[i+2] = f.pixels[i+2], f.pixels[i]
			}
		}
		im = &image.RGBA{Pix: f.pixels, Stride: 4 * f.w, Rect: image.Rect(0, 0, f.w, f.h)}
	} else {
		var err error
		im, err = decodePhoto(raw)
		if err != nil {
			return nil
		}
	}
	w, h := im.Bounds().Dx(), im.Bounds().Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	if n := max(w, h); n > 160 {
		dst := image.NewRGBA(image.Rect(0, 0, max(1, w*160/n), max(1, h*160/n)))
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), im, im.Bounds(), draw.Src, nil)
		im = dst
	}
	var buf bytes.Buffer
	if (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, im) != nil {
		return nil
	}
	return buf.Bytes()
}
