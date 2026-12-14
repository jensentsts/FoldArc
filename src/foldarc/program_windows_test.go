//go:build !portable

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Opt-in integration test. Only the tiny fixture built here is executed.
func TestSystemProgramLaunch(t *testing.T) {
	if os.Getenv("FOLDARC_TEST_LAUNCH") != "1" {
		t.Skip("requires a Windows desktop")
	}
	d := t.TempDir()
	src := filepath.Join(d, "fixture.go")
	must(t, os.WriteFile(src, []byte(`package main
import "os"
func main(){
 b,err:=os.ReadFile("neighbor.txt")
 if err==nil{_ = os.WriteFile("opened.txt",b,0600)}
}`), 0600))
	dir := filepath.Join(d, "测试 目录")
	must(t, os.Mkdir(dir, 0700))
	cmd := exec.Command("go", "build", "-ldflags=-H=windowsgui", "-o", filepath.Join(dir, "demo.exe"), src)
	hideHelper(cmd)
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(string(data), err)
	}
	must(t, os.WriteFile(filepath.Join(dir, "neighbor.txt"), []byte("FoldArc"), 0600))
	file := filepath.Join(d, "sample.7z")
	must(t, pack(context.Background(), []string{dir}, file, "fast", nil))
	a := newApp()
	defer a.shutdown()
	a.open(file, "")
	waitView(t, a, func() bool { return !a.v.Busy })
	waitForFile := func(output string) {
		t.Helper()
		for i := 0; i < 100; i++ {
			if b, err := os.ReadFile(output); err == nil && string(b) == "FoldArc" {
				time.Sleep(100 * time.Millisecond)
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("child did not find its working directory", output)
	}
	for idx, e := range a.b.items {
		if e.name != "测试 目录/demo.exe" {
			continue
		}
		a.act(command{Op: "enter", Index: idx})
		if a.v.Dialog == nil {
			t.Fatal("no prompt")
		}
		a.act(command{Op: "answer", Request: a.v.Dialog.ID, Index: 2})
		waitView(t, a, func() bool { return !a.v.Busy })
		waitForFile(filepath.Join(a.v.Result, "测试 目录", "opened.txt"))
		a.explore(dir, "demo.exe", "start")
		waitView(t, a, func() bool { return !a.v.Busy })
		a.act(command{Op: "enter", Index: -1})
		waitForFile(filepath.Join(dir, "opened.txt"))
		return
	}
	t.Fatal("no fixture")
}
func TestProgramConfirmation(t *testing.T) {
	a := demoBook(t, "bin/demo.exe", "bin/config.ini", "runtime/data.dat")
	var launched string
	a.edit.launch = func(file string) error { launched = file; return nil }
	if a.menuFor(0) != "programMenu" {
		t.Fatal("missing run menu")
	}
	enter := func(choice int) {
		a.act(command{Op: "enter", Index: 0})
		if a.v.Dialog == nil || a.v.Dialog.Secondary != "解压并运行" || launched != "" {
			t.Fatal("missing prompt")
		}
		a.act(command{Op: "answer", Request: a.v.Dialog.ID, Index: choice})
		waitView(t, a, func() bool { return !a.v.Busy })
	}
	enter(0)
	if _, err := os.Stat(filepath.Join(filepath.Dir(a.b.file), "展览")); !os.IsNotExist(err) {
		t.Fatal("cancel extracted files")
	}
	a.changeTempRoot(t.TempDir())
	enter(1)
	if filepath.Dir(a.v.Result) != filepath.Dir(a.b.file) {
		t.Fatal("ordinary extract redirected")
	}
	if launched != "" {
		t.Fatal("launched after extract only")
	}
	enter(2)
	if filepath.Dir(a.v.Result) != filepath.Join(string(a.cfg.TempRoot), workFolder, "programs") {
		t.Fatal(a.v.Result)
	}
	if launched != filepath.Join(a.v.Result, "bin", "demo.exe") {
		t.Fatal(launched)
	}
	checkBytes(t, filepath.Join(a.v.Result, "bin", "config.ini"), []byte("bin/config.ini"))
	checkBytes(t, filepath.Join(a.v.Result, "runtime", "data.dat"), []byte("runtime/data.dat"))
	for _, n := range []string{"a.exe.lnk", "a.bat", "cmd.ps1", "x.dll", "a.exe ", "\u202efake.exe"} {
		if archiveProgram(n) {
			t.Fatal(n)
		}
	}
}

func TestLocalProgramOnlyOnOpen(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"游戏.EXE", "游戏.exe.lnk", "test.cmd", "test.ps1", "alias.url", "example.dll"} {
		must(t, os.WriteFile(filepath.Join(dir, name), []byte("fixture"), 0600))
	}
	a := newApp()
	defer a.shutdown()
	var attempts []string
	a.edit.launch = func(p string) error { attempts = append(attempts, p); return nil }
	a.explore(dir, "", "start")
	waitView(t, a, func() bool { return !a.v.Busy })
	for _, r := range a.v.Rows {
		attempts = nil
		a.act(command{Op: "select", Index: r.ID})
		a.menuFor(r.ID)
		if len(attempts) != 0 {
			t.Fatal("launch on selection", r)
		}
		a.act(command{Op: "enter", Index: r.ID})
		if r.Name == "游戏.EXE" || r.Name == "游戏.exe.lnk" {
			if !r.CanOpen || len(attempts) != 1 || attempts[0] != filepath.Join(dir, r.Name) {
				t.Fatal(r, attempts)
			}
		} else if len(attempts) != 0 {
			t.Fatal("unexpected launch", r)
		}
	}
}
