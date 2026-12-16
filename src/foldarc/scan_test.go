package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDirectoryScanMatchesStandardReader(t *testing.T) {
	root := t.TempDir()
	// Several OS reads, multiple pages, Unicode surrogate pairs, nested
	// entries that must not be included, and a link when the OS permits it.
	const n = 1456
	for i := range n {
		leaf := fmt.Sprintf("%d. 归档 📚 资料 - %02d", i, i%71)
		p := filepath.Join(root, leaf)
		if i%24 == 0 {
			must(t, os.Mkdir(p, 0700))
			must(t, os.WriteFile(filepath.Join(p, "ignored"), nil, 0600))
		} else {
			must(t, os.WriteFile(p, []byte(leaf), 0600))
		}
	}
	check := func() {
		ctx := t.Context()
		f, err := os.Open(root)
		must(t, err)
		ref := &book{file: root, local: true}
		must(t, scanStandard(ctx, f, ref))
		must(t, f.Close())
		b, err := readDirectory(ctx, root)
		must(t, err)
		defer b.Close()
		if len(b.items) != n || len(ref.items) != n || b.total != ref.total {
			t.Fatal(len(b.items), len(ref.items), b.total, ref.total)
		}
		want := map[string]entry{}
		for _, e := range ref.items {
			want[e.name] = e
		}
		for id, e := range b.items {
			if e.id != id || !reflect.DeepEqual(e, want[e.name]) {
				t.Fatalf("%+v, want %+v", e, want[e.name])
			}
			if !e.dir && id%73 == 1 {
				r, err := b.openMember(e)
				must(t, err)
				data, err := io.ReadAll(r)
				must(t, err)
				must(t, r.Close())
				if string(data) != e.name {
					t.Fatal(e.name, string(data))
				}
			}
		}
		must(t, b.buildTree(ctx))
		top := b.tree.dirs[rootID]
		if len(top.children) != n || top.bytes != b.total || top.files+top.folders != n {
			t.Fatal("tree mismatch")
		}
	}
	check()
	if os.Symlink(root, filepath.Join(root, "directory link")) == nil {
		check()
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := readDirectory(ctx, root); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestLazyMemberDispatch(t *testing.T) {
	b := book{file: t.TempDir(), local: true}
	for _, name := range []string{"..", "../outside", "inside/file", ""} {
		if r, err := b.openMember(entry{name: name, disk: true}); err == nil {
			r.Close()
			t.Fatal("opened invalid leaf", name)
		}
	}
	e := entry{name: "path.txt", disk: true}
	must(t, os.WriteFile(filepath.Join(b.file, e.name), []byte("disk"), 0600))
	e.open = func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("ref")), nil }
	r, err := b.openMember(e)
	must(t, err)
	data, err := io.ReadAll(r)
	must(t, err)
	must(t, r.Close())
	if string(data) != "ref" {
		t.Fatal("station reference bypassed")
	}
	e.open = nil
	b.local = false
	if r, err := b.openMember(e); err == nil {
		r.Close()
		t.Fatal("archive entry opened disk path")
	}
}
