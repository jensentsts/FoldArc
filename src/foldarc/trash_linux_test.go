package main

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDesktopTrash(t *testing.T) {
	if os.Getenv("FOLDARC_TEST_RECYCLE") != "1" {
		t.Skip("uses gio with an isolated Trash")
	}
	if _, err := exec.LookPath("gio"); err != nil {
		t.Skip("no gio")
	}
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	t.Setenv("FOLDARC_CONFIG_DIR", filepath.Join(root, "cfg"))
	dir := filepath.Join(root, "items")
	must(t, os.Mkdir(dir, 0700))
	files := []deleteItem{{file: filepath.Join(dir, "1 - 单个文件.txt"), size: 3}, {file: filepath.Join(dir, "folder"), dir: true}}
	must(t, os.Mkdir(files[1].file, 0700))
	must(t, os.WriteFile(files[0].file, []byte("abc"), 0600))
	must(t, os.WriteFile(filepath.Join(files[1].file, "nested.txt"), []byte("xyz"), 0600))
	a := newApp()
	defer a.shutdown()
	a.cfg.HideTree, a.cfg.HidePreview = true, true
	b, err := readDirectory(context.Background(), dir)
	must(t, err)
	a.b = b
	a.list()
	a.act(command{Op: "all"})
	if len(a.deleteTargets()) != 2 {
		t.Fatal("wrong trash targets")
	}
	s := &localSession{app: a, host: "localhost", secret: "isolated"}
	request := func(visit uint64) {
		body := fmt.Sprintf(`{"Op":"trashLocal","Visit":%d,"Revision":%d}`, visit, a.revision)
		req := httptest.NewRequest("POST", "http://localhost/api", strings.NewReader(body))
		req.Header.Set("Origin", "http://localhost")
		req.Header.Set("X-FoldArc", s.secret)
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatal("request failed", rec.Code)
		}
	}
	request(a.v.Visit + 1)
	if a.v.Dialog != nil || a.v.Busy {
		t.Fatal("accepted stale request")
	}
	a.drain()
	request(a.v.Visit)
	if a.v.Dialog == nil || !a.v.Dialog.Deletion {
		t.Fatal("missing prompt", a.v.Status)
	}
	a.act(command{Op: "answer", Request: a.v.Dialog.ID, Index: 1})
	waitView(t, a, func() bool { return !a.v.Busy && len(a.order) == 0 })
	for _, f := range files {
		if _, err := os.Lstat(f.file); !os.IsNotExist(err) {
			t.Fatal("not moved", err)
		}
		p := filepath.Join(root, "data", "Trash", "files", filepath.Base(f.file))
		want := "abc"
		if f.dir {
			p = filepath.Join(p, "nested.txt")
			want = "xyz"
		}
		data, err := os.ReadFile(p)
		if err != nil || string(data) != want {
			t.Fatal("wrong trash contents", p, err)
		}
	}
}
