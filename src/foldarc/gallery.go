package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"os"

	"path/filepath"
	"strings"
	"time"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

// Frames belong to the single background decoder. Published pixels are immutable.
type frame struct {
	pos, w, h int
	pixels    []byte
	vector    []byte
}

var errFrameDone = errors.New("frame found")

const frameBudget = 160 << 20

type frames struct{ recent []*frame }

func (c *frames) get(pos int) *frame {
	for i, f := range c.recent {
		if f.pos == pos {
			copy(c.recent[1:i+1], c.recent[:i])
			c.recent[0] = f
			return f
		}
	}
	return nil
}
func (c *frames) put(f *frame) {
	size := len(f.pixels) + len(f.vector)
	n := 0
	for _, old := range c.recent {
		size += len(old.pixels) + len(old.vector)
		if size > frameBudget || n >= 4 {
			break
		}
		n++
	}
	next := make([]*frame, n+1)
	next[0] = f
	copy(next[1:], c.recent[:n])
	c.recent = next
}

// Limit each read and probe for EOF, including a CRC error returned with
// the final chunk. Do not allocate the full declared size for an empty stream.
func readSized(ctx context.Context, r io.Reader, size int64) ([]byte, error) {
	if size < 0 || size > maxImage {
		return nil, errors.New("无效的预览大小")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	limit := int(size) + 1
	buf := make([]byte, min(limit, 64<<10))
	for pos, stalls := 0, 0; ; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if pos == len(buf) {
			if pos == limit {
				return nil, errors.New("文件大于目录记录")
			}
			full := make([]byte, limit)
			copy(full, buf)
			buf = full
		}
		part := buf[pos:min(pos+(256<<10), len(buf))]
		n, err := r.Read(part)
		if n < 0 || n > len(part) {
			return nil, io.ErrUnexpectedEOF
		}
		pos += n
		if err == io.EOF {
			if int64(pos) != size {
				return nil, io.ErrUnexpectedEOF
			}
			return buf[:pos], nil
		}
		if err != nil {
			return nil, err
		}
		if n == 0 {
			stalls++
			if stalls >= 100 {
				return nil, io.ErrNoProgress
			}
		} else {
			stalls = 0
		}
	}
}

// Image readers also run outside the archive job in background gallery and
// thumbnail workers. Unwind the member stream before reporting a failure.
func (b *book) visitPictures(ctx context.Context, ids map[int]bool, fn visitor) (err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("无法解码图片")
		}
	}()
	return b.each(ctx, ids, fn)
}

func (b *book) pictureBytes(ctx context.Context, id int) ([]byte, error) {
	if id < 0 || id >= len(b.items) {
		return nil, errors.New("未找到图片")
	}
	e := b.items[id]
	if e.size > maxImage {
		return nil, errors.New("图片文件超过 128 MiB，请使用外部看图")
	}
	var data []byte
	err := b.visitPictures(ctx, map[int]bool{id: true}, func(_ int, _ entry, r io.Reader) error {
		var x error
		data, x = readSized(ctx, r, e.size)
		if x != nil {
			return x
		}
		return errFrameDone
	})
	if err != errFrameDone {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return data, ctx.Err()
}

func (b *book) readFrame(ctx context.Context, pos int) (*frame, error) {
	if pos < 0 || pos >= len(b.photos) {
		return nil, errors.New("未找到图片")
	}
	id := b.photos[pos]
	data, err := b.pictureBytes(ctx, id)
	if err != nil {
		return nil, err
	}
	if isVector(b.items[id].name) {
		f, err := vectorFrame(ctx, data, false)
		if f != nil {
			f.pos = pos
		}
		return f, err
	}
	im, err := decodePhoto(data)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	w, h := im.Bounds().Dx(), im.Bounds().Dy()
	// This freshly decoded image has no other owners. Opaque PNGs, BMPs
	// and QOI often already have a tightly packed pixel buffer.
	rgba, ok := im.(*image.RGBA)
	if !ok || rgba.Stride != w*4 || len(rgba.Pix) != 4*w*h {
		rgba = image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(rgba, rgba.Bounds(), im, im.Bounds().Min, draw.Src)
	}
	f := displayFrame(rgba)
	f.pos = pos
	return f, nil
}

func (f *frame) png(w io.Writer) error {
	return (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(w, &image.RGBA{Pix: f.pixels, Stride: 4 * f.w, Rect: image.Rect(0, 0, f.w, f.h)})
}
func cacheBase(file string) (string, error) {
	if file != "" {
		return filepath.Join(filepath.Dir(file), ".FoldArc-cache"), nil
	}
	p, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(p, "FoldArc", "albums"), nil
}
func cleanAlbums(file string, all bool) error {
	base, err := cacheBase(file)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(base)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, d := range entries {
		if !d.IsDir() || !strings.HasPrefix(d.Name(), "gallery-") {
			continue
		}
		dir := filepath.Join(base, d.Name())
		marker := filepath.Join(dir, ".foldarc-complete")
		if info, x := os.Stat(marker); x == nil && (all || time.Since(info.ModTime()) > 24*time.Hour) {
			if x = os.RemoveAll(dir); x != nil {
				return x
			}
		}
	}
	return nil
}
func (b *book) album(ctx context.Context, pos int, notify progress) (string, error) {
	if pos < 0 || pos >= len(b.photos) {
		return "", errors.New("没有可用图片")
	}
	if b.kind == "folder" {
		return filepath.Join(b.file, b.items[b.photos[pos]].name), nil
	}
	r := jobRoot(ctx)
	if b.albumDir != "" && b.albumRoot == r {
		files, readErr := os.ReadDir(b.albumDir)
		if readErr == nil && len(files) == len(b.photos) && files[pos].Type().IsRegular() && picture(files[pos].Name()) && strings.HasPrefix(files[pos].Name(), fmt.Sprintf("%07d_", pos+1)) {
			return filepath.Join(b.albumDir, files[pos].Name()), nil
		}
	}
	var base string
	var err error
	if r != "" {
		base, err = r.dir("albums")
	} else {
		base, err = cacheBase(b.outputFile())
		if err == nil {
			if e := os.MkdirAll(base, 0700); e != nil {
				base, err = cacheBase("")
			}
		}
	}
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(base, 0700); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(base, "gallery-")
	if err != nil {
		return "", err
	}
	images := filepath.Join(dir, "images")
	if err = b.unpack(ctx, images, nil, true, notify); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	if err = b.protectTemp(ctx, images); err != nil {
		return "", err
	}
	files, err := os.ReadDir(images)
	if err != nil || len(files) != len(b.photos) {
		os.RemoveAll(dir)
		return "", fmt.Errorf("外部相册生成失败")
	}
	if err = os.WriteFile(filepath.Join(dir, ".foldarc-complete"), []byte(filepath.Base(dir)), 0600); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	b.albumDir = images
	b.albumRoot = r
	return filepath.Join(images, files[pos].Name()), nil
}
