package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	securezip "github.com/yeka/zip"
)

func awaitOpen(t *testing.T, a *app) {
	t.Helper()
	waitView(t, a, func() bool { return !a.v.Busy })
}

func enterNamed(t *testing.T, a *app, name string) {
	t.Helper()
	for _, r := range a.v.Rows {
		if r.Name == name {
			a.act(command{Op: "enter", Index: r.ID})
			awaitOpen(t, a)
			return
		}
	}
	t.Fatal("missing row", name)
}

func TestNestedPasswordIsolation(t *testing.T) {
	ctx := context.Background()
	const name = "同名.zip"
	const first = "outside-1"
	const second = "inside-2"
	note := filepath.Join(t.TempDir(), "随笔.txt")
	must(t, os.WriteFile(note, []byte("内容"), 0600))
	inner := filepath.Join(t.TempDir(), name)
	outer := filepath.Join(t.TempDir(), name)
	must(t, packWithPassword(ctx, []string{note}, inner, "normal", second, nil))
	must(t, packWithPassword(ctx, []string{inner}, outer, "normal", first, nil))
	a := newApp()
	defer a.shutdown()
	a.cfg.Reveal = false
	a.open(outer, "")
	awaitOpen(t, a)
	checkPrompt := func(level string, reuse bool) {
		t.Helper()
		d := a.v.Dialog
		if d == nil || !d.Secret || d.Name != "" || !strings.Contains(d.Detail, level) || (d.Secondary != "") != reuse {
			t.Fatalf("wrong prompt %+v", d)
		}
		data, err := json.Marshal(a.v)
		must(t, err)
		if strings.Contains(string(data), first) || strings.Contains(string(data), second) {
			t.Fatal("password leaked to view")
		}
	}
	checkPrompt("1", false)
	reply(t, a, 1, first)
	if !a.v.CanUp || a.v.Depth != 0 || a.menuFor(a.v.Rows[0].ID) != "archivesMenu" {
		t.Fatal("outer archive")
	}
	parent := a.b
	enterNamed(t, a, name)
	checkPrompt("2", true)
	scratch := a.pending.temp
	if scratch == "" {
		t.Fatal("expected staged inner archive")
	}
	reply(t, a, 2, "")
	checkPrompt("2", true)
	if a.pending.temp != scratch || a.b != parent || a.b.password != first {
		t.Fatal("wrong password changed parent or restaged member")
	}
	reply(t, a, 0, "")
	if _, err := os.Stat(scratch); !errors.Is(err, os.ErrNotExist) || a.pending != nil || a.v.Depth != 0 || a.selectedPaths() != name {
		t.Fatal("cancel did not restore parent", err)
	}
	enterNamed(t, a, name)
	reply(t, a, 1, second)
	if a.v.Dialog != nil || a.v.Depth != 1 || !a.b.nested || a.b.password != second || a.b.outputFile() != outer || a.b.formatForUpdate() != "" || a.b.tempDir == "" {
		t.Fatal("inner archive", a.v.Status)
	}
	child := a.b
	scratch = child.tempDir
	a.act(command{Op: "smart"})
	awaitOpen(t, a)
	if filepath.Dir(a.v.Result) != filepath.Dir(outer) {
		t.Fatal("unexpected extraction path", a.v.Result)
	}
	data, err := os.ReadFile(a.v.Result)
	must(t, err)
	if string(data) != "内容" {
		t.Fatal("incorrect extraction")
	}
	a.act(command{Op: "up"})
	awaitOpen(t, a)
	if _, err := os.Stat(scratch); !errors.Is(err, os.ErrNotExist) || a.b != parent || child.password != "" || a.b.password != first || !a.v.CanForward || a.selectedPaths() != name {
		t.Fatal("did not restore outer archive", err)
	}
	a.act(command{Op: "forwardDir"})
	awaitOpen(t, a)
	checkPrompt("2", true)
	reply(t, a, 0, "")
	a.act(command{Op: "up"})
	awaitOpen(t, a)
	if !a.v.Local || a.selectedPaths() != outer || parent.password != "" || !a.v.CanForward {
		t.Fatal("did not return to file manager", a.selectedPaths())
	}
	a.act(command{Op: "forwardDir"})
	awaitOpen(t, a)
	checkPrompt("1", false)
	reply(t, a, 0, "")
	if !a.v.Local || a.selectedPaths() != outer {
		t.Fatal("cancel lost local selection")
	}
}

func TestNestedReadersAndVolumes(t *testing.T) {
	ctx := context.Background()
	note := filepath.Join(t.TempDir(), "note.txt")
	must(t, os.WriteFile(note, []byte("hello"), 0600))
	inner := filepath.Join(t.TempDir(), "inner.zip")
	must(t, pack(ctx, []string{note}, inner, "normal", nil))
	for _, tt := range []struct {
		ext, mode string
		direct    bool
	}{
		{"zip", "store", true}, {"zip", "max", false}, {"tar.gz", "normal", false},
	} {
		t.Run(tt.ext+tt.mode, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "outer."+tt.ext)
			must(t, pack(ctx, []string{inner}, file, tt.mode, nil))
			a := newApp()
			defer a.shutdown()
			a.open(file, "")
			awaitOpen(t, a)
			enterNamed(t, a, "inner.zip")
			if a.v.Depth != 1 || (a.b.section != nil) != tt.direct || (a.b.tempDir == "") != tt.direct || member(t, a.b, "note.txt") != "hello" {
				t.Fatal("unexpected reader")
			}
			a.act(command{Op: "dir", Index: -2})
			awaitOpen(t, a)
			if a.b.file != file || a.selectedPaths() != "inner.zip" {
				t.Fatal("breadcrumb")
			}
		})
	}
	split := filepath.Join(t.TempDir(), "split.zip")
	payload := filepath.Join(t.TempDir(), "payload.bin")
	must(t, os.WriteFile(payload, make([]byte, 90<<10), 0600))
	must(t, packVolumes(ctx, []string{note, payload}, split, "store", "", 64<<10, nil))
	parts, err := filepath.Glob(split + ".*")
	must(t, err)
	if len(parts) < 2 {
		t.Fatal("no volumes")
	}
	file := filepath.Join(t.TempDir(), "volumes.zip")
	must(t, pack(ctx, parts, file, "store", nil))
	a := newApp()
	defer a.shutdown()
	a.open(file, "")
	awaitOpen(t, a)
	enterNamed(t, a, "split.zip.002")
	if a.v.Depth != 1 || a.b.parts == nil || member(t, a.b, "note.txt") != "hello" {
		t.Fatal("nested split")
	}
}

func TestExplorerFoldersPhotosAndPacking(t *testing.T) {
	dir := images(t)
	a := newApp()
	defer a.shutdown()
	a.explore(filepath.Dir(dir), "", "start")
	awaitOpen(t, a)
	enterNamed(t, a, filepath.Base(dir))
	if !a.v.Local || a.v.HasArchive || !a.v.CanBack || len(a.b.photos) != 3 || len(a.v.Rows) != 5 {
		t.Fatal("file manager omitted entries")
	}
	enterNamed(t, a, "空目录")
	a.act(command{Op: "backDir"})
	awaitOpen(t, a)
	if a.b.file != dir || !a.v.CanForward || a.selectedPaths() != filepath.Join(dir, "空目录") {
		t.Fatal("back", a.selectedPaths())
	}
	a.act(command{Op: "forwardDir"})
	awaitOpen(t, a)
	if a.b.file != filepath.Join(dir, "空目录") {
		t.Fatal("forward")
	}
	a.act(command{Op: "up"})
	awaitOpen(t, a)
	var opened string
	a.edit.launch = func(file string) error { opened = file; return nil }
	enterNamed(t, a, "第1张.png")
	if opened != filepath.Join(dir, "第1张.png") {
		t.Fatal("default photo handler", opened)
	}
	a.act(command{Op: "photo", Index: a.b.photos[0]})
	waitView(t, a, func() bool { return a.v.Screen == "gallery" && a.current != nil })
	a.act(command{Op: "step", Index: 1})
	if a.b.items[a.b.photos[a.pos]].name != "第2张.png" {
		t.Fatal("photo order")
	}
	a.act(command{Op: "list"})
	a.act(command{Op: "all"})
	if a.v.Selected != 5 || a.menuFor(a.v.Rows[0].ID) != "localManyMenu" {
		t.Fatal("local menu")
	}
	a.act(command{Op: "packSelection"})
	if a.v.Screen != "create" || len(a.files) != 5 {
		t.Fatal("pack selection")
	}
}

func TestExplorerFocusAfterRoot(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 120; i++ {
		must(t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("file%03d.txt", i)), nil, 0600))
	}
	p := filepath.Join(dir, "z-last.zip")
	must(t, pack(context.Background(), []string{filepath.Join(dir, "file001.txt")}, p, "store", nil))
	a := newApp()
	defer a.shutdown()
	a.open(p, "")
	awaitOpen(t, a)
	a.act(command{Op: "up"})
	awaitOpen(t, a)
	if !a.v.Local || a.v.MatchCount != 121 || a.selectedPaths() != p || a.v.ScrollRow != 115 || a.v.Rows[len(a.v.Rows)-1].Mark == "" {
		t.Fatal("selection should be visible on return", a.v.ScrollRow)
	}
	a.act(command{Op: "search", Text: "file015"})
	if a.v.MatchCount != 1 {
		t.Fatal("local search")
	}
	a.act(command{Op: "up"})
	if a.b.file != dir || a.v.Query != "" || a.v.MatchCount != 121 {
		t.Fatal("clear local search before going up")
	}
}

func TestEncryptedZipStreaming(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		method securezip.EncryptionMethod
		length int64
	}{
		{securezip.StandardEncryption, 65537}, {securezip.AES256Encryption, bufferedAES + 65537},
	} {
		path := filepath.Join(t.TempDir(), "test.zip")
		f, err := os.Create(path)
		must(t, err)
		z := securezip.NewWriter(f)
		w, err := z.Encrypt("data.bin", "example", tc.method)
		must(t, err)
		_, err = io.CopyN(w, rand.New(rand.NewSource(1)), tc.length)
		must(t, err)
		must(t, z.Close())
		must(t, f.Close())
		if b, err := openBook(ctx, path, ""); !needsPassword(err) {
			b.Close()
			t.Fatal("missing password", err)
		}
		b, err := openBook(ctx, path, "example")
		must(t, err)
		err = b.unpack(ctx, "", nil, false, nil)
		b.Close()
		must(t, err)
		if tc.method == securezip.StandardEncryption {
			continue
		}
		r, err := zip.OpenReader(path)
		must(t, err)
		off, err := r.File[0].DataOffset()
		must(t, err)
		must(t, r.Close())
		f, err = os.OpenFile(path, os.O_RDWR, 0600)
		must(t, err)
		var buf [1]byte
		_, err = f.ReadAt(buf[:], off+1024)
		must(t, err)
		buf[0] ^= 1
		_, err = f.WriteAt(buf[:], off+1024)
		must(t, err)
		must(t, f.Close())
		b, err = openBook(ctx, path, "example")
		must(t, err)
		err = b.unpack(ctx, "", nil, false, nil)
		b.Close()
		if !errors.Is(err, securezip.ErrAuthentication) {
			t.Fatal("authentication", err)
		}
	}
}

func TestLargeNestedSample(t *testing.T) {
	file := os.Getenv("FOLDARC_NESTED_SAMPLE")
	if file == "" {
		t.Skip("set FOLDARC_NESTED_SAMPLE to a ZIP with a nested archive above 512 MiB")
	}
	a := newApp()
	defer a.shutdown()
	a.open(file, "")
	awaitOpen(t, a)
	for _, r := range a.v.Rows {
		if !r.Archive || a.b.items[r.ID].size <= 512<<20 {
			continue
		}
		enterNamed(t, a, r.Name)
		if a.v.Depth != 1 || a.v.MatchCount == 0 {
			t.Fatal("large nested archive not opened")
		}
		tmp := a.b.tempDir
		a.act(command{Op: "up"})
		awaitOpen(t, a)
		if _, err := os.Stat(tmp); tmp != "" && !errors.Is(err, os.ErrNotExist) {
			t.Fatal("leftover data", err)
		}
		return
	}
	t.Fatal("large member missing")
}
