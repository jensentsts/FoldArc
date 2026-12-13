//go:build !portable

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func isolatedTransfers(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", root)
	base, err := transferBase()
	must(t, err)
	if base != filepath.Join(root, "FoldArc", "transfers") {
		t.Fatal("cache isolation failed")
	}
	return base
}

// Stage a real archive, including overlapping folder selections, and present
// colliding names without overwriting a selected or an unrelated file.
func TestTransferStaging(t *testing.T) {
	base := isolatedTransfers(t)
	src := t.TempDir()
	dirs := []string{"A", "B", "图片"}
	sources := []string{}
	for _, name := range dirs {
		path := filepath.Join(src, name)
		sources = append(sources, path)
		must(t, os.Mkdir(path, 0700))
		must(t, os.WriteFile(filepath.Join(path, "sample.txt"), []byte(name), 0600))
	}
	must(t, os.WriteFile(filepath.Join(src, "B", "sample (2).txt"), []byte("other"), 0600))
	file := filepath.Join(src, "test.zip")
	ctx := context.Background()
	must(t, pack(ctx, sources, file, "normal", nil))
	b, err := openBook(ctx, file, "")
	must(t, err)
	defer b.Close()
	a := newApp()
	a.b = b
	a.selection = map[int]bool{}
	for i, item := range b.items {
		if !item.dir || item.name == "图片/" {
			a.selection[i] = true
		}
	}
	batch, err := a.prepareTransfer(ctx, nil)
	must(t, err)
	if filepath.Dir(batch.dir) != base || len(batch.paths) != 4 {
		t.Fatalf("unexpected transfer: %+v", batch)
	}
	for _, p := range batch.paths {
		name := filepath.Base(p)
		want := map[string]string{"sample.txt": "A", "sample (2).txt": "other", "sample (3).txt": "B", "图片": "图片"}[name]
		if name == "图片" {
			p = filepath.Join(p, "sample.txt")
		}
		got, err := os.ReadFile(p)
		must(t, err)
		if string(got) != want {
			t.Fatalf("unexpected file %q contents %q", name, got)
		}
	}
	// A normal cleanup preserves fresh data. A stale entry is removed without
	// touching unmarked or forged directories, originals, or the archive itself.
	other := filepath.Join(base, "transfer-unrelated")
	must(t, os.Mkdir(other, 0700))
	must(t, os.WriteFile(filepath.Join(other, transferMarker), []byte("unrelated"), 0600))
	must(t, expireTransfers(time.Now().Add(-transferTTL)))
	if _, err = os.Stat(batch.paths[0]); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * transferTTL)
	must(t, os.Chtimes(filepath.Join(batch.dir, transferMarker), old, old))
	must(t, expireTransfers(time.Now().Add(-transferTTL)))
	if _, err = os.Stat(batch.dir); !os.IsNotExist(err) {
		t.Fatal("stale staging cache retained")
	}
	batch, err = a.prepareTransfer(ctx, nil)
	must(t, err)
	must(t, cleanTransfers())
	if _, err = os.Stat(batch.dir); !os.IsNotExist(err) {
		t.Fatal("manual cleanup failed")
	}
	for _, p := range []string{other, file, filepath.Join(src, "B", "sample.txt")} {
		if _, err = os.Stat(p); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTransferLocalAlbum(t *testing.T) {
	base := isolatedTransfers(t)
	src := images(t)
	b, err := openBook(context.Background(), src, "")
	must(t, err)
	defer b.Close()
	a := &app{b: b, selection: map[int]bool{0: true, 2: true}}
	batch, err := a.prepareTransfer(context.Background(), nil)
	must(t, err)
	if batch.dir != "" || !slices.Equal(batch.paths, []string{filepath.Join(src, b.items[0].name), filepath.Join(src, b.items[2].name)}) {
		t.Fatal(batch)
	}
	if _, err = os.Stat(base); !os.IsNotExist(err) {
		t.Fatal("local album was staged")
	}
}

func TestTransferBounds(t *testing.T) {
	base := isolatedTransfers(t)
	a := &app{b: &book{kind: "zip", items: []entry{{name: "../outside"}}}, selection: map[int]bool{0: true}}
	if _, err := a.prepareTransfer(context.Background(), nil); err == nil {
		t.Fatal("unsafe name accepted")
	}
	a.b.items[0] = entry{name: "oversize.bin", size: maxTransferSize + 1}
	if _, err := a.prepareTransfer(context.Background(), nil); err == nil {
		t.Fatal("oversized transfer accepted")
	}
	a.b.items[0] = entry{name: "file.bin"}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := a.prepareTransfer(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := os.Stat(base); !os.IsNotExist(err) {
		t.Fatal("aborted transfer touched the cache")
	}
}

func TestTransferRepeatedFolders(t *testing.T) {
	b := &book{items: []entry{{name: "./", dir: true}, {name: "Folder/", dir: true}, {name: "./Folder/", dir: true}, {name: "Folder/item"}}}
	roots, err := transferRoots(b, map[int]bool{0: true, 1: true, 2: true, 3: true})
	must(t, err)
	if !slices.Equal(roots, []string{"Folder"}) {
		t.Fatal(roots)
	}
}
