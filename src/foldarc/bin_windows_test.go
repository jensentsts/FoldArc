//go:build !portable

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Opt in on a local volume with the Windows Recycle Bin enabled. Never
// purge the bin. Only restore the IDs returned for this test batch.
func TestWindowsRecycleRoundTrip(t *testing.T) {
	if os.Getenv("FOLDARC_TEST_RECYCLE") != "1" {
		t.Skip("uses the system Recycle Bin")
	}
	for _, mode := range []int{deleteRecycle, deleteSystem, deletePermanent} {
		root := t.TempDir()
		files := []deleteItem{{file: filepath.Join(root, "叠卷测试 file.txt"), size: 3}, {file: filepath.Join(root, "另一个文件夹"), dir: true}}
		must(t, os.WriteFile(files[0].file, []byte("abc"), 0600))
		must(t, os.Mkdir(files[1].file, 0700))
		nested := filepath.Join(files[1].file, "child.txt")
		must(t, os.WriteFile(nested, []byte("xyz"), 0600))
		ids, err := removeWithShell(context.Background(), 0, files, mode)
		t.Logf("mode %d, recycled %d items, error %v", mode, len(ids), err)
		must(t, err)
		for _, f := range files {
			if _, err = os.Lstat(f.file); !os.IsNotExist(err) {
				t.Fatal("item remains", err)
			}
		}
		if mode == deletePermanent {
			if len(ids) != 0 {
				t.Fatal("permanent entered bin")
			}
			continue
		}
		if len(ids) != len(files) {
			t.Fatal("missing Shell receipts")
		}
		for _, rec := range ids {
			if rec.original != files[0].file && rec.original != files[1].file {
				t.Fatal("wrong target", rec.original)
			}
		}
		// Recreating a path must not overwrite that file or partially
		// restore another member of this batch.
		must(t, os.WriteFile(files[0].file, []byte("new"), 0600))
		if e := restoreFromBin(context.Background(), 0, ids); e == nil {
			t.Fatal("restored over a conflict")
		}
		if data, e := os.ReadFile(files[0].file); e != nil || string(data) != "new" {
			t.Fatal("overwrote a conflict")
		}
		if _, e := os.Stat(files[1].file); !os.IsNotExist(e) {
			t.Fatal("partially restored a conflicting batch")
		}
		must(t, os.Remove(files[0].file))
		must(t, restoreFromBin(context.Background(), 0, ids))
		for p, want := range map[string]string{files[0].file: "abc", nested: "xyz"} {
			data, e := os.ReadFile(p)
			if e != nil || string(data) != want {
				t.Fatal("not restored", p, e)
			}
		}
	}
}
