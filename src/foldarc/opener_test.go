package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenSourceFromArchive(t *testing.T) {
	for _, env := range []string{"LOCALAPPDATA", "HOME", "XDG_CACHE_HOME"} {
		t.Setenv(env, t.TempDir())
	}
	for _, op := range []string{"enter", "editFile"} {
		t.Run(op, func(t *testing.T) {
			a := demoBook(t, "示例.Py")
			a.toggleLock()
			r := a.v.Rows[0]
			if !r.CanOpen || a.menuFor(r.ID) != "filesMenu" || !a.present().Current.CanOpen {
				t.Fatal("source inaccessible")
			}
			var opened, chosen string
			a.edit.launch = func(f string) error { opened = f; return nil }
			a.edit.choose = func(f string) error { chosen = f; return errOpenCanceled }
			a.act(command{Op: op, Index: r.ID})
			waitView(t, a, func() bool { return !a.v.Busy })
			if filepath.Base(opened) != r.Name || chosen != "" || len(a.edit.copies) != 1 {
				t.Fatal(opened, chosen, a.v.Status)
			}
			must(t, os.WriteFile(opened, []byte("unsaved change"), 0600))
			a.act(command{Op: "chooseEditor"})
			b, err := os.ReadFile(opened)
			if err != nil || string(b) != "unsaved change" || chosen != opened || len(a.edit.copies) != 1 || a.v.Failed {
				t.Fatal("cancelled picker lost previous changes", err, a.v.Status)
			}
			a.act(command{Op: "review"})
			waitView(t, a, func() bool { return !a.v.Busy })
			if a.v.Dialog == nil || a.v.Dialog.Primary != "应用更改" {
				t.Fatal("no writeback prompt", a.v.Dialog)
			}
		})
	}
}

func TestApplicationChooserFallback(t *testing.T) {
	for _, env := range []string{"LOCALAPPDATA", "HOME", "XDG_CACHE_HOME"} {
		t.Setenv(env, t.TempDir())
	}
	for _, tc := range []struct {
		name       string
		tryDefault bool
	}{
		{"报告.py", true}, {"报告.docx", true}, {"README", true}, {"数据.foldarcdat", true}, {"主板.kicad_pcb", true}, {"图纸.dwg", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := demoBook(t, tc.name)
			id := a.v.Rows[0].ID
			calls := 0
			var temp string
			a.edit.launch = func(f string) error { calls++; return errNoAssociation }
			a.edit.choose = func(f string) error { temp = f; return errOpenCanceled }
			a.act(command{Op: "enter", Index: id})
			waitView(t, a, func() bool { return !a.v.Busy })
			if (calls == 1) != tc.tryDefault || filepath.Base(temp) != tc.name || a.v.Failed || a.present().Editing != 0 || a.v.Status != "已取消" {
				t.Fatal("chooser not reached or stale state", calls, temp, a.v.Status)
			}
			if _, err := os.Stat(temp); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("orphaned copy", err)
			}
		})
	}
	for _, name := range []string{"a.exe", "a.lnk", "run.cmd", "a.desktop", "a.py.exe", "start.url", "a.bat", "a.js", "a.ps1", "a.py:abc"} {
		if canChooseEditor(name) {
			t.Fatal("unsafe type", name)
		}
	}
	for name, want := range map[string]bool{"pycharm64": true, "Code": true, "Visual Studio Code": true, "Notepad++": true, "py": false, "python3": false, "Python Launcher": false, "pythonw": false, "": false} {
		if sourceEditor(name) != want {
			t.Fatal("incorrect editor detection", name)
		}
	}
}
