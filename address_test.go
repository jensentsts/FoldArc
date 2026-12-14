package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestAddressNavigation(t *testing.T) {
	const deep = "01 起点/02/03/04/05/06/07/.临时目录"
	a := demoBook(t, deep+"/文件.txt", "01 起点/另一目录/1.md", "empty/")
	outer := a.b.file
	jump := func(text string) { a.act(command{Op: "address", Text: text}); awaitOpen(t, a) }
	jump("/" + deep)
	full := outer + "!/" + deep
	if a.v.Address != full || len(a.v.Crumbs) != 9 || a.v.Crumbs[8].Name != ".临时目录" {
		t.Fatal(a.v.Crumbs, a.v.Address)
	}
	middle := a.v.Crumbs[3].ID
	a.act(command{Op: "dir", Index: middle})
	if !strings.HasSuffix(a.v.Address, "!/01 起点/02/03") {
		t.Fatal(a.v.Address)
	}
	jump("../../另一目录")
	if a.v.Rows[0].Name != "1.md" {
		t.Fatal(a.v.Rows)
	}
	a.act(command{Op: "search", Text: "1"})
	jump(full)
	if a.query != "" || a.v.Address != full {
		t.Fatal(a.v.Address, a.query)
	}
	a.act(command{Op: "address", Text: "missing"})
	if !a.v.Failed || a.v.Address != full {
		t.Fatal(a.v.Status, a.v.Address)
	}
	a.act(command{Op: "address", Text: ".."})
	if !strings.HasSuffix(a.v.Address, "/07") {
		t.Fatal(a.v.Address)
	}
	jump("/")
	if a.v.Address != outer || a.v.Failed {
		t.Fatal(a.v.Address, a.v.Status)
	}
	jump(filepath.Dir(outer))
	if !a.v.Local {
		t.Fatal(a.v.Status)
	}
	jump("\"" + full + "\"")
	if a.v.Local || a.v.Address != full || a.v.MatchCount != 1 {
		t.Fatal(a.v.Status, a.v.Address)
	}
}

func TestAddressLocalFileIsOnlySelected(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "A & B", "read me.txt")
	must(t, os.Mkdir(filepath.Dir(file), 0700))
	must(t, os.WriteFile(file, []byte("test"), 0600))
	a := newApp()
	defer a.shutdown()
	a.explore(root, "", "start")
	awaitOpen(t, a)
	a.act(command{Op: "address", Text: filepath.Join("A & B", "read me.txt")})
	awaitOpen(t, a)
	if a.v.Address != filepath.Dir(file) || a.v.Selected != 1 || a.v.Rows[0].Name != "read me.txt" {
		t.Fatal(a.v.Address, a.v.Rows)
	}
	a.act(command{Op: "backDir"})
	awaitOpen(t, a)
	if a.v.Address != root || !a.v.CanForward {
		t.Fatal(a.v.Address)
	}
	a.act(command{Op: "address", Text: "unknown-dir"})
	deadline := time.Now().Add(5 * time.Second)
	for a.v.Busy && time.Now().Before(deadline) {
		a.drain()
		time.Sleep(time.Millisecond)
	}
	if !a.v.Failed || a.v.Address != root || !a.v.CanForward {
		t.Fatal(a.v.Status)
	}
}

func TestAddressNestedPasswords(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "子目录")
	inner, outer := filepath.Join(root, "inner.zip"), filepath.Join(root, "outer.zip")
	must(t, os.Mkdir(sub, 0700))
	must(t, os.WriteFile(filepath.Join(sub, "x.txt"), []byte("ok"), 0600))
	must(t, packWithPassword(context.Background(), []string{sub}, inner, "normal", "inside123", nil))
	must(t, packWithPassword(context.Background(), []string{inner}, outer, "normal", "outside123", nil))
	a := newApp()
	defer a.shutdown()
	a.explore(root, "", "start")
	awaitOpen(t, a)
	full := outer + "!/inner.zip!/子目录"
	a.act(command{Op: "address", Text: full})
	awaitOpen(t, a)
	for _, pw := range []string{"outside123", "inside123"} {
		if a.v.Dialog == nil || !a.v.Dialog.Secret {
			t.Fatal("expected password prompt", a.v.Status)
		}
		reply(t, a, 1, pw)
	}
	if a.v.Address != full || a.v.Depth != 1 || a.v.Rows[0].Name != "x.txt" {
		t.Fatal(a.v.Address, a.v.Status)
	}
	a.act(command{Op: "dir", Index: a.v.Crumbs[0].ID})
	awaitOpen(t, a)
	if a.v.Address != outer || a.v.Depth != 0 || a.v.Selected != 1 {
		t.Fatal(a.v.Address)
	}
}

func TestWindowReuseAndSearch(t *testing.T) {
	names := make([]string, 230)
	for i := range names {
		names[i] = fmt.Sprintf("大目录/Note%d.TXT", 229-i)
	}
	a := demoBook(t, names...)
	a.browse(a.v.Rows[0].ID, true)
	a.act(command{Op: "all"})
	for _, start := range []int{1, 17, 12, 182, 150, 0} {
		a.act(command{Op: "scroll", Index: start})
		got := a.v
		a.rows()
		if !reflect.DeepEqual(got, a.v) || !got.AllSelected || a.selectedSize() != a.b.total {
			t.Fatal("wrong viewport", start)
		}
	}
	a.act(command{Op: "sort", Text: "name"})
	a.act(command{Op: "sort", Text: "name"})
	if a.v.Rows[0].Name != "Note229.TXT" {
		t.Fatal("descending")
	}
	a.act(command{Op: "sort", Text: "name"})
	if a.v.Rows[0].Name != "Note0.TXT" {
		t.Fatal("cached order changed")
	}
	a.act(command{Op: "search", Text: "大目录/NOTE12."})
	if a.v.MatchCount != 1 || a.v.Selected != 0 {
		t.Fatal(a.v.Rows)
	}
	for _, name := range []string{"aBc.TXT", "Kelvin", "ΣΜΟΣ", "𐐀.TXT", "𠮷年报.PDF", strings.Repeat("ABC", 180), "ȺÄ"} {
		for _, q := range []string{"a", "k", "abc", "σ", "𐐨", "年报.pdf", "ⱥä", "missing"} {
			if containsLower(name, q) != strings.Contains(strings.ToLower(name), q) {
				t.Fatalf("case mismatch %s %s", name, q)
			}
		}
	}
}
