package main

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStationReferenceFolderRoundTrip(t *testing.T) {
	a := newShelfTest(t)
	parent := t.TempDir()
	// Keep the simulated local disk outside the system temp directory.
	tmp := t.TempDir()
	for _, key := range []string{"TMP", "TEMP", "TMPDIR"} {
		t.Setenv(key, tmp)
	}
	dir := filepath.Join(parent, "资料")
	doc := filepath.Join("子目录", "介绍.txt")
	must(t, os.MkdirAll(filepath.Join(dir, "子目录", "空文件夹"), 0700))
	must(t, os.WriteFile(filepath.Join(dir, doc), []byte("原稿"), 0600))
	a.cfg.Station.State = activated
	a.explore(parent, "", "start")
	awaitOpen(t, a)
	a.act(command{Op: "select", Index: a.order[0]})
	a.act(command{Op: "sendStation"})
	awaitOpen(t, a)
	if a.v.Failed {
		t.Fatal(a.v.Status)
	}
	s, err := a.cfg.store(stationID)
	must(t, err)
	rs, err := s.index()
	must(t, err)
	if len(rs) != 1 || rs[0].Ref == nil || rs[0].Bytes != 0 {
		t.Fatal("must be a reference", rs, os.TempDir())
	}
	if _, err = os.Lstat(filepath.Join(s.files, "资料")); !os.IsNotExist(err) {
		t.Fatal("placeholder created")
	}
	a.act(command{Op: "shelfOpen", Index: stationID})
	awaitOpen(t, a)
	if len(a.order) != 1 || !a.b.items[a.order[0]].dir {
		t.Fatal("missing virtual folder", a.v.Status)
	}
	a.act(command{Op: "select", Index: a.order[0]})
	check := func(want string) {
		t.Helper()
		batch, err := a.prepareTransfer(context.Background(), nil)
		must(t, err)
		if len(batch.paths) != 1 || filepath.Base(batch.paths[0]) != "资料" {
			t.Fatal(batch.paths)
		}
		if batch.dir != "" {
			defer os.RemoveAll(batch.dir)
		}
		data, err := os.ReadFile(filepath.Join(batch.paths[0], doc))
		must(t, err)
		if string(data) != want {
			t.Fatal(string(data))
		}
		_, err = os.Stat(filepath.Join(batch.paths[0], "子目录", "空文件夹"))
		must(t, err)
	}
	check("原稿")
	moved := filepath.Join(parent, "原件改名")
	must(t, os.Rename(dir, moved))
	must(t, os.Mkdir(dir, 0700))
	must(t, os.WriteFile(filepath.Join(moved, doc), []byte("改过了"), 0600))
	check("改过了")
	// Exercise the UI path too, including alias staging into a draft.
	a.act(command{Op: "packSelection"})
	awaitOpen(t, a)
	if !a.v.Draft || len(a.files) != 1 {
		t.Fatal("cannot create draft from reference", a.v.Status)
	}
	out := filepath.Join(t.TempDir(), "评审资料.zip")
	must(t, pack(context.Background(), a.files, out, "normal", nil))
	z, err := zip.OpenReader(out)
	must(t, err)
	defer z.Close()
	f, err := z.Open("资料/子目录/介绍.txt")
	must(t, err)
	content, err := io.ReadAll(f)
	must(t, err)
	must(t, f.Close())
	if string(content) != "改过了" {
		t.Fatal("wrong file in ZIP")
	}
	a.openShelf(stationID)
	awaitOpen(t, a)
	a.act(command{Op: "select", Index: a.order[0]})
	must(t, os.Rename(moved, filepath.Join(t.TempDir(), "移走")))
	if _, err = a.prepareTransfer(context.Background(), nil); !errors.Is(err, errBrokenReference) {
		t.Fatal("stale reference accepted", err)
	}
	must(t, s.prune(nil, nil, true))
	if _, err = os.Stat(dir); err != nil {
		t.Fatal("source touched", err)
	}
}

func TestStationPoliciesAndAlias(t *testing.T) {
	a := newShelfTest(t)
	a.cfg.Station.State = activated
	s, e := a.cfg.store(stationID)
	must(t, e)
	must(t, s.ensure())
	src := filepath.Join(t.TempDir(), "原名.txt")
	must(t, os.WriteFile(src, []byte("first"), 0600))
	ctx := context.Background()
	s.policy.Storage = stationLink
	if _, e = s.insert(ctx, []capture{{Name: "屏幕.png", Data: []byte("x")}}, nil); !errors.Is(e, errNeedsCopy) {
		t.Fatal("clipboard reference", e)
	}
	input := capture{File: src, Name: "原名.txt", Kind: "文本"}
	_, e = s.insert(ctx, []capture{input}, nil)
	must(t, e)
	records, e := s.index()
	must(t, e)
	must(t, s.rename(records[0], "清单.txt"))
	if _, e = os.Stat(src); e != nil {
		t.Fatal("alias renamed the source")
	}
	s.policy.Storage = stationCopy
	_, e = s.insert(ctx, []capture{input}, nil)
	must(t, e)
	must(t, os.WriteFile(src, []byte("second"), 0600))
	copied, e := os.ReadFile(filepath.Join(s.files, "原名.txt"))
	must(t, e)
	if string(copied) != "first" {
		t.Fatal("snapshot lost")
	}
	records, e = s.index()
	must(t, e)
	for _, r := range records {
		if r.Name == "清单.txt" && r.Ref == nil {
			t.Fatal("broken alias")
		}
	}
}

func TestUserPluginInstallIsolation(t *testing.T) {
	a := newShelfTest(t)
	a.act(command{Op: "shelfSettings"})
	file := filepath.Join("..", "..", "docs", "examples", "review-shelf.json")
	a.installPluginFile([]string{file})
	if len(a.cfg.userRows()) != 1 || a.cfg.enabled(3) {
		t.Fatal("install must be off", a.v.Status)
	}
	if panel := a.present().Plugins; panel == nil || panel.Diagnostic == "" || panel.Diagnostic == a.v.Status {
		t.Fatal("installation guidance must stay on the plugin page")
	}
	a.installPluginFile([]string{file})
	if len(a.cfg.userRows()) != 1 || !a.v.Failed {
		t.Fatal("duplicate", a.v.Status)
	}
	a.act(command{Op: "plugin", Index: 3, Text: "on"})
	if !a.cfg.enabled(3) {
		t.Fatal("enable failed", a.v.Status)
	}
	a.act(command{Op: "shelfOpen", Index: 3})
	awaitOpen(t, a)
	if a.v.Shelf != 3 {
		t.Fatal("custom root", a.v.Status)
	}
	f := filepath.Join(t.TempDir(), "笔记.md")
	must(t, os.WriteFile(f, []byte("notes"), 0600))
	a.manualFiles([]string{f})
	awaitOpen(t, a)
	if len(a.order) != 1 {
		t.Fatal("custom storage", a.v.Status)
	}
	s, e := a.cfg.store(3)
	must(t, e)
	broken, e := pluginFile(1)
	must(t, e)
	must(t, os.WriteFile(broken, []byte("{oops"), 0600))
	b := newApp()
	b.loadPreferences()
	defer b.shutdown()
	b.cfg.TempRoot = a.cfg.TempRoot
	if !b.cfg.enabled(3) || b.cfg.enabled(4) || !strings.Contains(b.plugins.notice, "1") {
		t.Fatal("corrupt slot interrupted startup", b.plugins.notice)
	}
	b.act(command{Op: "shelfSettings"})
	b.act(command{Op: "plugin", Index: 3, Text: "remove"})
	if len(b.cfg.userRows()) != 0 {
		t.Fatal("uninstall")
	}
	data, e := os.ReadFile(filepath.Join(s.files, "笔记.md"))
	must(t, e)
	if string(data) != "notes" {
		t.Fatal("payload lost")
	}
	b.installPluginFile([]string{file})
	if b.cfg.provider(3).ID != "review-desk" || b.cfg.enabled(3) {
		t.Fatal("reinstall", b.v.Status)
	}
}

type faultyPluginDevice struct{ fakeDevice }

func (*faultyPluginDevice) Sequence() uintptr { panic("device unavailable") }
func TestPluginPanicBoundary(t *testing.T) {
	if !historyAvailable {
		t.Skip("native clipboard only")
	}
	a := newShelfTest(t)
	a.cfg.Clip.State = activated
	a.cfg.Station.State = activated
	a.device = &faultyPluginDevice{}
	a.pluginTick()
	if a.cfg.enabled(clipID) || !a.cfg.enabled(stationID) || a.plugins.notice == "" {
		t.Fatal("plugin isolation", a.v.Status)
	}
}

func TestStationSmartCopiesTemporaryContents(t *testing.T) {
	a := newShelfTest(t)
	a.cfg.Station.State = activated
	s, err := a.cfg.store(stationID)
	must(t, err)
	must(t, s.ensure())
	if s.policy.Storage != stationAuto {
		t.Fatal("unexpected default storage")
	}
	tmp := t.TempDir()
	for _, k := range []string{"TEMP", "TMP", "TMPDIR"} {
		t.Setenv(k, tmp)
	}
	file := filepath.Join(tmp, "temporary.txt")
	must(t, os.WriteFile(file, []byte("retain me"), 0600))
	_, err = s.insert(context.Background(), []capture{{File: file, Kind: "文本", Name: filepath.Base(file)}}, nil)
	must(t, err)
	must(t, os.Remove(file))
	got, err := os.ReadFile(filepath.Join(s.files, filepath.Base(file)))
	must(t, err)
	if string(got) != "retain me" {
		t.Fatal("temporary payload lost")
	}
}
