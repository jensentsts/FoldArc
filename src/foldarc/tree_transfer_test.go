//go:build !windows || portable

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPortableFolderDropInPlace(t *testing.T) {
	dir := t.TempDir()
	a := &app{b: &book{local: true, file: dir}, v: view{Screen: "list", Local: true}}
	file, sub := filepath.Join(dir, "file.txt"), filepath.Join(dir, "sub")
	paths := []string{file, sub}
	a.portableDrop(paths, dir, true)
	a.portableDrop(paths, sub, true)
	if a.v.Busy || a.v.Dialog != nil || a.revision != 0 {
		t.Fatal("same place drop triggered a transfer")
	}
	if sameDropLocation([]string{file, filepath.Join(sub, "file.txt")}, dir) || sameDropLocation([]string{file}, sub) {
		t.Fatal("a different parent or destination must allow a transfer")
	}
}

func TestPortableFolderDrop(t *testing.T) {
	dir, dest := t.TempDir(), t.TempDir()
	from := filepath.Join(dir, "notes")
	file := filepath.Join(dir, "test.docx")
	must(t, os.Mkdir(from, 0700))
	must(t, os.WriteFile(filepath.Join(from, "inside.txt"), []byte("content"), 0600))
	must(t, os.WriteFile(file, []byte("doc"), 0600))
	paths := []string{from, file}
	must(t, portableTransfer(t.Context(), paths, dest, false))
	for _, base := range []string{dir, dest} {
		b, err := os.ReadFile(filepath.Join(base, "notes", "inside.txt"))
		must(t, err)
		if string(b) != "content" {
			t.Fatal("lost directory contents")
		}
	}
	if err := portableTransfer(t.Context(), paths, dest, true); !errors.Is(err, os.ErrExist) {
		t.Fatalf("overwriting existing content: %v", err)
	}
	if err := portableTransfer(t.Context(), paths, from, false); err == nil {
		t.Fatal("recursive copy")
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	moved := t.TempDir()
	if err := portableTransfer(ctx, paths, moved, true); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	must(t, portableTransfer(t.Context(), paths, moved, true))
	b, err := os.ReadFile(filepath.Join(moved, "test.docx"))
	must(t, err)
	if string(b) != "doc" {
		t.Fatal("corrupt file")
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("move left the original file")
	}
}
