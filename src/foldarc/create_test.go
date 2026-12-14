package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewWriters(t *testing.T) {
	ctx := context.Background()
	for _, ext := range []string{"7z", "rar", "iso"} {
		t.Run(ext, func(t *testing.T) {
			dir := t.TempDir()
			base := filepath.Join(dir, "中文 资料")
			must(t, os.MkdirAll(filepath.Join(base, "空目录"), 0700))
			must(t, os.WriteFile(filepath.Join(base, "空文件"), nil, 0600))
			for _, n := range []int{0, 150} {
				for i := 0; i < n; i++ {
					name := fmt.Sprintf("图片 %03d.txt", i)
					must(t, os.WriteFile(filepath.Join(base, name), []byte(strings.Repeat(name, i+1)), 0600))
				}
				out := filepath.Join(dir, fmt.Sprintf("样本%d.%s", n, ext))
				must(t, pack(ctx, []string{base}, out, "normal", nil))
				b, err := openBook(ctx, out, "")
				must(t, err)
				dest := out + "-result"
				must(t, b.unpack(ctx, dest, nil, false, nil))
				b.Close()
				if _, err = os.Stat(filepath.Join(dest, "中文 资料", "空目录")); err != nil {
					t.Fatal(err)
				}
				checkBytes(t, filepath.Join(dest, "中文 资料", "空文件"), nil)
				for i := 0; i < n; i++ {
					name := fmt.Sprintf("图片 %03d.txt", i)
					checkBytes(t, filepath.Join(dest, "中文 资料", name), []byte(strings.Repeat(name, i+1)))
				}
			}
		})
	}
}
