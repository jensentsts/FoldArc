package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSpanned(t *testing.T) {
	for _, pw := range []string{"", "test"} {
		ctx := context.Background()
		base := t.TempDir()
		input := filepath.Join(base, "测试.dat")
		target := filepath.Join(base, "spread.zip")
		payload := make([]byte, 258004)
		r := uint32(34345)
		for i := range payload {
			r ^= r << 13
			r ^= r >> 17
			r ^= r << 5
			payload[i] = byte(r)
		}
		must(t, os.WriteFile(input, payload, 0600))
		must(t, packSpanned(ctx, []string{input}, target, "store", pw, 65536, nil))
		for i, file := range []string{target, zipPartPath(target, 1), zipPartPath(target, 2)} {
			b, err := openBook(ctx, file, pw)
			must(t, err)
			dest := filepath.Join(base, string(rune('a'+i)))
			must(t, b.unpack(ctx, dest, nil, false, nil))
			if b.parts == nil || b.formatForUpdate() != "" || b.file != target {
				t.Fatal("volume not recognized")
			}
			b.Close()
			checkBytes(t, filepath.Join(dest, "测试.dat"), payload)
		}
		if err := packSpanned(ctx, []string{input}, target, "store", pw, 65536, nil); err == nil {
			t.Fatal("replaced parts")
		}
		must(t, os.Remove(zipPartPath(target, 2)))
		if _, err := openBook(ctx, target, pw); err == nil || !strings.Contains(err.Error(), ".z02") {
			t.Fatal(err)
		}
	}
}
