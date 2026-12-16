package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestShelfPublicationWithSharingConflict(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "source"), filepath.Join(dir, "destination")
	lock := func() windows.Handle {
		path, err := windows.UTF16PtrFromString(from)
		must(t, err)
		h, err := windows.CreateFile(path, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
		must(t, err)
		return h
	}
	must(t, os.WriteFile(from, []byte("original"), 0600))
	h := lock()
	if err := renameExclusive(from, to); err == nil {
		windows.CloseHandle(h)
		t.Fatal("expected sharing conflict")
	}
	closed := make(chan struct{})
	time.AfterFunc(32*time.Millisecond, func() { windows.CloseHandle(h); close(closed) })
	err := publishShelfItem(t.Context(), from, to)
	<-closed
	must(t, err)
	must(t, os.WriteFile(from, []byte("replacement"), 0600))
	if err := publishShelfItem(t.Context(), from, to); err == nil {
		t.Fatal("replaced existing file")
	}
	if content, err := os.ReadFile(to); err != nil || string(content) != "original" {
		t.Fatal("original lost", err)
	}
	h = lock()
	defer windows.CloseHandle(h)
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	if err := publishShelfItem(ctx, from, to+".pending"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("cancel blocked publish", err)
	}
	if err := publishShelfItem(t.Context(), from, to+".busy"); err == nil {
		t.Fatal("unexpected success while busy")
	}
	if content, err := os.ReadFile(from); err != nil || string(content) != "replacement" {
		t.Fatal("pending source lost", err)
	}
}

// Exercise a real non-delete-sharing handle. A short indexer lock must
// not force a complete repack. A competing edit must never be overwritten.
func TestVerifiedPublicationContention(t *testing.T) {
	for _, mode := range []string{"release", "changed", "cancel", "saveAsCollision"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			file := func(name, text string) *book {
				p := filepath.Join(dir, name)
				must(t, os.WriteFile(p, []byte(text), 0600))
				fi, err := os.Stat(p)
				must(t, err)
				if !os.SameFile(fi, fi) {
					t.Fatal("identity unavailable")
				}
				return &book{file: p, snapshot: fi}
			}
			b, ready := file("old.zip", "original"), file("new.zip", "verified")
			path, err := windows.UTF16PtrFromString(ready.file)
			must(t, err)
			h, err := windows.CreateFile(path, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
			must(t, err)
			done := make(chan error, 1)
			time.AfterFunc(40*time.Millisecond, func() {
				var change error
				if mode == "changed" {
					change = os.WriteFile(b.file, []byte("edits elsewhere"), 0600)
				}
				done <- errors.Join(change, windows.CloseHandle(h))
			})
			ctx := t.Context()
			if mode == "cancel" {
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
			}
			err = publishVerified(ctx, ready, b.file, b, mode != "saveAsCollision")
			must(t, <-done)
			want := "original"
			switch mode {
			case "release":
				must(t, err)
				want = "verified"
			case "changed":
				want = "edits elsewhere"
			case "cancel":
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			}
			if mode != "release" && err == nil {
				t.Fatal("published when target was not safe")
			}
			got, err := os.ReadFile(b.file)
			must(t, err)
			if string(got) != want {
				t.Fatalf("destination = %q, want %q", got, want)
			}
		})
	}
}
