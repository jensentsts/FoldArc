package main

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Cap central-directory reads even for archives with misleading entry counts.
type directoryReader struct {
	ctx  context.Context
	r    io.ReaderAt
	left int64
}

func (r *directoryReader) ReadAt(p []byte, off int64) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if int64(len(p)) > r.left {
		return 0, errors.New("目录过大，请双击打开压缩包")
	}
	n, e := r.r.ReadAt(p, off)
	r.left -= int64(n)
	return n, e
}
func (d *previewData) zipDirectory(ctx context.Context, r io.ReaderAt, n int64) error {
	z, err := zip.NewReader(&directoryReader{ctx, r, 12 << 20}, n)
	if err != nil {
		return err
	}
	d.add("section", fmt.Sprintf("内含 %d 项", len(z.File)))
	d.Note = "双击打开压缩包"
	seen := map[string]bool{}
	for _, f := range z.File {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		name := strings.ReplaceAll(f.Name, "\\\\", "/")
		parts := strings.SplitN(name, "/", 10)
		prefix := ""
		for i, part := range parts {
			if part == "" {
				continue
			}
			prefix += part + "/"
			if seen[prefix] {
				continue
			}
			seen[prefix] = true
			label := strings.Repeat("　", i) + shorten(part, 80)
			if i < len(parts)-1 {
				d.add("text", label+"/")
			} else {
				d.add("text", label+"   ·   "+size(int64(f.UncompressedSize64)))
			}
			if len(d.Lines) >= maxLines-1 {
				d.Note = "仅显示部分目录，双击打开压缩包"
				return nil
			}
		}
	}
	return nil
}
