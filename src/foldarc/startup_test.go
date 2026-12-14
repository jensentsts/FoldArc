package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestInitialArchiveFrame(t *testing.T) {
	for _, shell := range []bool{false, true} {
		a := newApp()
		file := filepath.Join(t.TempDir(), "资料.zip")
		must(t, os.WriteFile(file, previewZip(t, map[string]string{"hello.txt": "demo"}), 0600))
		if shell {
			a.shellAction("open", []string{file})
		} else {
			a.drop([]string{file})
		}
		first := a.present()
		if first.Screen != "list" || first.Title != "资料.zip" || !first.Busy || !first.Opening || len(first.Rows) > 0 {
			t.Fatal("unexpected initial frame", first)
		}
		awaitOpen(t, a)
		if a.v.Screen != "list" || a.v.Opening || len(a.v.Rows) != 1 {
			t.Fatal("archive failed to replace loading state")
		}
		a.shutdown()
	}
	a := newApp()
	if a.v.Screen != "home" {
		t.Fatal("ordinary startup")
	}
	a.open(filepath.Join(t.TempDir(), "missing.zip"), "")
	defer a.shutdown()
	deadline := time.After(5 * time.Second)
	for a.v.Busy {
		select {
		case update := <-a.update:
			update()
		case <-deadline:
			t.Fatal("failed open timed out")
		}
	}
	if !a.v.Failed || a.v.Opening || a.v.Screen != "home" {
		t.Fatal("cannot recover after failed open", a.v)
	}
}

func TestInitialPasswordCancel(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	dir := t.TempDir()
	f := filepath.Join(dir, "report.md")
	z := filepath.Join(dir, "report.zip")
	must(t, os.WriteFile(f, []byte("test"), 0600))
	must(t, packWithPassword(context.Background(), []string{f}, z, "normal", "test123", nil))
	a.drop([]string{z})
	awaitOpen(t, a)
	if a.v.Screen != "list" || !a.v.Opening || a.v.Dialog == nil || !a.v.Dialog.Secret {
		t.Fatal("password prompt lost archive context")
	}
	a.act(command{Op: "answer", Request: a.v.Dialog.ID, Index: 0})
	if a.v.Screen != "home" || a.v.Opening || a.v.Dialog != nil || a.pending != nil {
		t.Fatal("password cancellation did not return to home")
	}
}
