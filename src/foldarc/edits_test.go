package main

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func reply(t *testing.T, a *app, n int, text string) {
	t.Helper()
	if a.v.Dialog == nil {
		t.Fatal("missing prompt", a.v.Status)
	}
	a.act(command{Op: "answer", Request: a.v.Dialog.ID, Index: n, Text: text})
	deadline := time.Now().Add(10 * time.Second)
	for a.v.Busy && time.Now().Before(deadline) {
		a.drain()
		time.Sleep(time.Millisecond)
	}
	if a.v.Busy {
		t.Fatal("answer timed out")
	}
}
func member(t *testing.T, b *book, name string) string {
	t.Helper()
	for id, e := range b.items {
		if e.name != name {
			continue
		}
		var data bytes.Buffer
		err := b.each(context.Background(), map[int]bool{id: true}, func(_ int, _ entry, r io.Reader) error { _, err := io.Copy(&data, r); return err })
		must(t, err)
		return data.String()
	}
	t.Fatalf("missing %s", name)
	return ""
}
func TestEditArchiveTransactions(t *testing.T) {
	for _, ext := range createFormats[:8] {
		t.Run(ext, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			sub := filepath.Join(dir, "展览")
			must(t, os.Mkdir(sub, 0700))
			f := filepath.Join(sub, "01.txt")
			must(t, os.WriteFile(f, []byte("ok"), 0600))
			original := filepath.Join(dir, "改."+ext)
			must(t, pack(ctx, []string{sub}, original, "normal", nil))
			b, err := openBook(ctx, original, "")
			must(t, err)
			defer func() { b.Close() }()
			must(t, b.buildTree(ctx))
			c, err := b.renamePlan(b.tree.dirs[rootID].children[0], "新目录")
			must(t, err)
			next, err := c.commit(ctx, b, original, nil)
			must(t, err)
			b.Close()
			b = next
			if member(t, b, "新目录/01.txt") != "ok" {
				t.Fatal("lost file")
			}
			must(t, os.WriteFile(f, []byte("abc"), 0600))
			c, err = b.addPlan(ctx, b.tree.dirs[rootID].children[0], []string{f})
			must(t, err)
			if len(c.conflicts) != 1 {
				t.Fatal(c)
			}
			target := filepath.Join(dir, "副本."+ext)
			next, err = c.commit(ctx, b, target, nil)
			must(t, err)
			if member(t, b, "新目录/01.txt") != "ok" || member(t, next, "新目录/01.txt") != "abc" {
				t.Fatal("replacement")
			}
			next.Close()
			if _, err = c.commit(ctx, b, target, nil); err == nil {
				t.Fatal("overwrote a copy")
			}
			c, err = b.addPlan(ctx, rootID, []string{f})
			must(t, err)
			next, err = c.commit(ctx, b, original, nil)
			must(t, err)
			b.Close()
			b = next
			if member(t, b, "01.txt") != "abc" {
				t.Fatal("add")
			}
			c = changes{drop: b.rawIDs(map[int]bool{b.tree.dirs[rootID].dirs[0]: true})}
			next, err = c.commit(ctx, b, original, nil)
			must(t, err)
			b.Close()
			b = next
			if b.tree.raw != 1 || member(t, b, "01.txt") != "abc" {
				t.Fatal("remove subtree")
			}
		})
	}
}
func TestEditPromptsAndGuards(t *testing.T) {
	a := demoBook(t, "hello.txt", "other.md")
	a.toggleLock()
	src := a.b.file
	before, err := os.ReadFile(src)
	must(t, err)
	id := a.order[0]
	a.menuFor(id)
	a.act(command{Op: "delete"})
	serial := a.v.Dialog.ID
	a.act(command{Op: "answer", Request: serial + 1, Index: 1})
	if a.v.Dialog == nil {
		t.Fatal("stale response")
	}
	reply(t, a, 0, "")
	a.act(command{Op: "rename"})
	reply(t, a, 1, "../escape")
	if !a.v.Failed {
		t.Fatal("unsafe leaf")
	}
	a.act(command{Op: "rename"})
	reply(t, a, 1, "other.md")
	if !a.v.Failed {
		t.Fatal("name collision")
	}
	a.act(command{Op: "rename"})
	reply(t, a, 1, "after.txt")
	reply(t, a, 0, "")
	after, err := os.ReadFile(src)
	must(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("cancel wrote files")
	}
	a.act(command{Op: "delete"})
	reply(t, a, 1, "")
	if a.v.Failed || a.b.tree.raw != 1 {
		t.Fatal(a.v.Status)
	}
	a.act(command{Op: "all"})
	a.act(command{Op: "delete"})
	reply(t, a, 1, "")
	if a.v.Failed || a.b.tree.raw != 0 {
		t.Fatal("delete last item", a.v.Status)
	}
}
func TestEditorCloseAndConflict(t *testing.T) {
	for _, env := range []string{"LOCALAPPDATA", "HOME", "XDG_CACHE_HOME"} {
		t.Setenv(env, t.TempDir())
	}
	a := demoBook(t, "文件.docx", "文件.txt")
	a.toggleLock()
	var current string
	a.edit.launch = func(file string) error { current = file; return nil }
	idle := func() { waitView(t, a, func() bool { return !a.v.Busy }) }
	a.act(command{Op: "enter", Index: a.order[0]})
	idle()
	if current == "" || len(a.edit.copies) != 1 {
		t.Fatal(a.v.Status)
	}
	original := filepath.Base(current)
	data := strings.Repeat("x", len(original))
	info, err := os.Stat(current)
	must(t, err)
	must(t, os.WriteFile(current, []byte(data), 0600))
	must(t, os.Chtimes(current, time.Now(), info.ModTime()))
	lock := filepath.Join(filepath.Dir(current), "~$docx")
	must(t, os.WriteFile(lock, []byte("Word"), 0600))
	a.act(command{Op: "quit"})
	idle()
	if a.edit.exit || a.v.Dialog == nil || a.v.Dialog.Primary != "重新检查" {
		t.Fatal("did not detect office lock")
	}
	must(t, os.Remove(lock))
	reply(t, a, 1, "")
	if a.v.Dialog == nil || a.v.Dialog.Primary != "应用更改" {
		t.Fatal("missed same size edit")
	}
	reply(t, a, 0, "")
	if a.edit.exit || member(t, a.b, original) != original {
		t.Fatal("cancel lost changes")
	}
	a.act(command{Op: "review"})
	idle()
	must(t, os.WriteFile(current, []byte("saved again"), 0600))
	reply(t, a, 1, "")
	if !a.v.Failed || len(a.edit.copies) != 1 || member(t, a.b, original) != original {
		t.Fatal("stale confirmation")
	}
	a.act(command{Op: "review"})
	idle()
	reply(t, a, 1, "")
	if len(a.edit.copies) != 0 || member(t, a.b, original) != "saved again" {
		t.Fatal("save", a.v.Status)
	}
	a.act(command{Op: "enter", Index: a.order[0]})
	idle()
	a.act(command{Op: "home"})
	idle()
	if a.v.Dialog == nil {
		t.Fatal("unlocked editor not acknowledged")
	}
	reply(t, a, 3, "")
	if a.v.Screen != "home" {
		t.Fatal(a.v)
	}
	_, err = os.Stat(current)
	must(t, err)
}
func TestRenameCopyAndRollback(t *testing.T) {
	a := demoBook(t, "folder/inside.txt", "sibling.txt")
	b := a.b
	plan, err := b.renamePlan(a.order[0], "other")
	must(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, x := plan.commit(ctx, b, b.file, nil); !errors.Is(x, context.Canceled) {
		t.Fatal("cancel", x)
	}
	copyBook, x := plan.commit(context.Background(), b, b.file+".zip", nil)
	must(t, x)
	copyBook.Close()
	if member(t, b, "folder/inside.txt") == "" {
		t.Fatal("destroyed original")
	}
	z, err := zip.OpenReader(b.file + ".zip")
	must(t, err)
	defer z.Close()
	if z.File[0].Name != "other/inside.txt" {
		t.Fatal(z.File[0].Name)
	}
	fi, err := os.Stat(b.file)
	must(t, err)
	b.snapshot = nil
	if _, err := plan.commit(context.Background(), b, b.file, nil); err == nil {
		t.Fatal("no original version guard")
	}
	b.snapshot = fi
}

func TestZipVideoRecoveryRequiresConsent(t *testing.T) {
	a := demoBook(t, "movie.mp4", "note.txt")
	a.b.rawZIP.File[0].CRC32 ^= 1
	a.b.rawZIP.File[1].CRC32 ^= 1
	var opened string
	a.edit.launch = func(file string) error { opened = file; return nil }
	enter := func(id int) { a.act(command{Op: "enter", Index: id}); waitView(t, a, func() bool { return !a.v.Busy }) }
	a.act(command{Op: "enter", Index: 1})
	deadline := time.Now().Add(5 * time.Second)
	for a.v.Busy && time.Now().Before(deadline) {
		a.drain()
		time.Sleep(time.Millisecond)
	}
	if !a.v.Failed || a.v.Dialog != nil || opened != "" {
		t.Fatal("unexpected document recovery")
	}
	enter(0)
	if opened != "" {
		t.Fatal("automatic recovery")
	}
	reply(t, a, 0, "")
	if opened != "" {
		t.Fatal("cancel ignored")
	}
	enter(0)
	reply(t, a, 1, "")
	data, err := os.ReadFile(opened)
	must(t, err)
	if string(data) != "movie.mp4" || len(a.edit.copies) != 0 {
		t.Fatal("unexpected recovered copy")
	}
	if _, err = a.b.workingCopy(context.Background(), 0, nil); !errors.Is(err, zip.ErrChecksum) {
		t.Fatal("normal verification changed", err)
	}
}
