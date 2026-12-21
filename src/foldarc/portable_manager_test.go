//go:build !windows || portable

package main

import (
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestPortableLocationNames(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows supplies shell names through its own provider")
	}
	a := newApp()
	defer a.shutdown()
	a.cfg.HideTree = true
	a.b = &book{file: systemRoot().address, local: true, kind: "folder", drives: []locationTile{{Name: "/"}}}
	a.list()
	a.widgetAction(widgetAction{Op: "state", LocationNames: map[string]string{"/": "Sample Disk"}})
	if len(a.v.Locations) != 1 || a.v.Locations[0].Title != "Sample Disk" {
		t.Fatalf("missing volume label: %+v", a.v.Locations)
	}
	a.widgetAction(widgetAction{Op: "state"})
	a.query = "sample"
	rows := a.displayDrives(a.b.drives)
	if len(rows) != 1 || rows[0].target().address != "/" || rows[0].Hits == "" {
		t.Fatalf("expected a named volume with its original path: %+v", rows)
	}
}

func TestPortableReveal(t *testing.T) {
	file := "/tmp/a b/文'件 #?%$;[]"
	var calls [][]string
	failures := 0
	run := func(name string, args ...string) error {
		calls = append(calls, append([]string{name}, args...))
		if len(calls) <= failures {
			return os.ErrNotExist
		}
		return nil
	}
	if revealPortable("darwin", file, run) != nil || !reflect.DeepEqual(calls, [][]string{{"/usr/bin/open", "-R", file}}) {
		t.Fatal(calls)
	}
	for failures = 0; failures <= 3; failures++ {
		calls = nil
		err := revealPortable("linux", file, run)
		if (err != nil) != (failures == 3) || len(calls) != min(3, failures+1) {
			t.Fatal(err, calls)
		}
		first := calls[0]
		arg := first[len(first)-2]
		uri, e := url.Parse(strings.TrimSuffix(strings.TrimPrefix(arg, "['"), "']"))
		if e != nil || first[0] != "gdbus" || first[len(first)-3] != "org.freedesktop.FileManager1.ShowItems" || uri.Scheme != "file" || uri.Path != file || strings.Count(arg, "'") != 2 {
			t.Fatal(calls)
		}
		if failures > 0 && !reflect.DeepEqual(calls[1], []string{"gio", "open", "/tmp/a b"}) {
			t.Fatal(calls)
		}
		if failures > 1 && !reflect.DeepEqual(calls[2], []string{"xdg-open", "/tmp/a b"}) {
			t.Fatal(calls)
		}
	}
	calls = nil
	for _, bad := range []string{"", "-x", "file://host/foo", "//host/foo", "/a\x00", "/\xff"} {
		if revealPortable("linux", bad, run) == nil || len(calls) != 0 {
			t.Fatal(bad, calls)
		}
	}
}
func TestPortableItemSelection(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "文 件 #%.txt")
	if err := os.WriteFile(file, []byte("sample"), 0600); err != nil {
		t.Fatal(err)
	}
	a := newApp()
	defer a.shutdown()
	a.explore(dir, "", "")
	awaitOpen(t, a)
	a.act(command{Op: "select", Index: 0})
	var opened string
	a.edit.launch = func(p string) error { opened = p; return nil }
	a.portableItem("openDefault", 0, a.v.Visit+1, a.revision)
	a.portableItem("openDefault", 0, a.v.Visit, a.revision+1)
	a.portableItem("openDefault", 1, a.v.Visit, a.revision)
	if opened != "" {
		t.Fatal("stale request", opened)
	}
	a.portableItem("openDefault", 0, a.v.Visit, a.revision)
	awaitOpen(t, a)
	if opened != file {
		t.Fatal("expected selected local document", opened, a.v.Status)
	}
}
func TestPortableManagerNonzeroExit(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("Unix desktop only")
	}
	var exit *exec.ExitError
	if err := runPortableManager("/usr/bin/false"); !errors.As(err, &exit) || exit.ExitCode() == 0 {
		t.Fatalf("nonzero exit was lost: %v", err)
	}
}

// The caller owns the disposable session bus and validates the received URI.
func TestPortableFileManagerBus(t *testing.T) {
	item := os.Getenv("FOLDARC_TEST_SHOW_ITEM")
	if runtime.GOOS != "linux" || item == "" {
		t.Skip("requires an isolated desktop bus")
	}
	if err := revealPortable("linux", item, func(name string, args ...string) error {
		if name != "gdbus" {
			t.Fatalf("unexpected fallback %q", name)
		}
		return runPortableManager(name, args...)
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRevealGroup(t *testing.T) {
	paths := []string{"/tmp/first file", "/tmp/second"}
	var calls [][]string
	run := func(name string, args ...string) error {
		calls = append(calls, append([]string{name}, args...))
		return nil
	}
	must(t, revealGroup("darwin", paths, run))
	must(t, revealGroup("linux", paths, run))
	if len(calls) != 2 || !reflect.DeepEqual(calls[0], []string{"/usr/bin/open", "-R", paths[0], paths[1]}) || calls[1][len(calls[1])-2] != "['file:///tmp/first%20file', 'file:///tmp/second']" {
		t.Fatal(calls)
	}
}
