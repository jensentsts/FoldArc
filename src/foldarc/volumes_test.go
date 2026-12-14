package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVolumeSize(t *testing.T) {
	for value, want := range map[string]int64{"": 0, "0": 0, "64KiB": 65536, "10": 10 << 20, "100M": 100 << 20, "1 GiB": 1 << 30, "1024G": 1 << 40} {
		got, err := volumeLimit(value)
		if err != nil || got != want {
			t.Fatal(value, got, err)
		}
	}
	for _, bad := range []string{"12k", "0M", "-1", "100TB", "1.5G", "1234567891234567890G"} {
		if _, err := volumeLimit(bad); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

func TestSplitArchives(t *testing.T) {
	ctx := context.Background()
	data := make([]byte, 235117)
	x := uint32(235)
	for i := range data {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		data[i] = byte(x)
	}
	const limit = 64 << 10
	for _, kind := range []string{"zip", "AES", "7z", "iso", "rar", "tar.gz", "tar.bz2", "tar.sz", "sz", "zlib"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			src := filepath.Join(dir, "样本.bin")
			ext, pw := kind, ""
			if kind == "AES" {
				ext = "zip"
				pw = "vol-test"
			}
			dst := src + "." + ext
			must(t, os.WriteFile(src, data, 0600))
			must(t, packVolumes(ctx, []string{src}, dst, "fast", pw, limit, nil))
			if _, err := os.Stat(dst); !os.IsNotExist(err) {
				t.Fatal("unexpected unsplit output")
			}
			if !archivePath(volumePath(dst, 2)) || stem(volumePath(dst, 1)) != "样本.bin" {
				t.Fatal("part name or archive detection")
			}
			for i := 1; i <= 3; i++ {
				info, err := os.Stat(volumePath(dst, i))
				must(t, err)
				if info.Size() != limit {
					t.Fatal(i, info.Size())
				}
			}
			b, err := openBook(ctx, volumePath(dst, 2), pw)
			must(t, err)
			if b.file != volumePath(dst, 1) || b.formatForUpdate() != "" || len(b.items) != 1 || b.total != int64(len(data)) {
				t.Fatal(b.kind, len(b.items), b.total)
			}
			out := filepath.Join(dir, "result")
			must(t, b.unpack(ctx, out, nil, false, nil))
			b.Close()
			checkBytes(t, filepath.Join(out, filepath.Base(src)), data)
			if packVolumes(ctx, []string{src}, dst, "fast", pw, limit, nil) == nil {
				t.Fatal("overwrote existing parts")
			}
			must(t, os.Remove(volumePath(dst, 2)))
			if _, err = openBook(ctx, volumePath(dst, 1), pw); err == nil || !strings.Contains(err.Error(), ".002") {
				t.Fatal("missing middle volume", err)
			}
		})
	}
}

func TestVolumeRollback(t *testing.T) {
	for _, cancelled := range []bool{true, false} {
		base := filepath.Join(t.TempDir(), "out.zip")
		ctx, cancel := context.WithCancel(context.Background())
		w, finish, err := archiveOutput(ctx, base, 64<<10)
		must(t, err)
		_, err = w.Write(make([]byte, 3<<16))
		must(t, err)
		if cancelled {
			cancel()
		} else {
			must(t, os.WriteFile(base+".002", []byte("keep"), 0600))
		}
		err = finish(nil)
		cancel()
		if err == nil || cancelled && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if !cancelled {
			checkBytes(t, base+".002", []byte("keep"))
		}
		list, err := os.ReadDir(filepath.Dir(base))
		must(t, err)
		for _, f := range list {
			if cancelled || f.Name() != "out.zip.002" {
				t.Fatal("partial files after error", f.Name())
			}
		}
	}
}
func TestPartsChanged(t *testing.T) {
	base := filepath.Join(t.TempDir(), "album.7z")
	for n := 1; n <= 2; n++ {
		must(t, os.WriteFile(volumePath(base, n), []byte("ABC"), 0600))
	}
	v, err := openVolumes(context.Background(), base+".001")
	must(t, err)
	defer v.Close()
	buf := make([]byte, 4)
	if n, x := v.ReadAt(buf, 1); n != 4 || x != nil || string(buf) != "BCAB" {
		t.Fatal(n, x, buf)
	}
	if n, x := v.ReadAt(buf, 5); n != 1 || x != io.EOF {
		t.Fatal(n, x)
	}
	must(t, os.WriteFile(base+".001", []byte("changed"), 0600))
	if _, err = v.ReadAt(buf, 0); err == nil {
		t.Fatal("stale first volume")
	}
}
