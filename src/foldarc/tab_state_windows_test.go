//go:build !portable

package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestTabTransferV2(t *testing.T) {
	path := t.TempDir()
	for _, name := range []string{"one.txt", "二.txt", "else.bin"} {
		if err := os.WriteFile(filepath.Join(path, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	root := location{file: systemRoot().address, local: true, screen: "list", places: locationSelection{paths: map[string]bool{"device:id": true}, focus: "device:id"}}
	at := location{file: path, local: true, screen: "list", query: "txt", sort: "date", descending: true, scroll: 83.25, anchor: "二.txt", selected: map[string]bool{"one.txt": true, "二.txt": true}}
	payload := encodeTab(managerTab{quickLook: true, at: at, past: []location{root, at}, future: []location{root}})
	tab, ok := decodeTab(payload)
	if !ok || !tab.quickLook || !strings.Contains(payload, `"sort":"modified"`) || !strings.Contains(payload, `"kind":"root","path":""`) || len(tab.past) != 2 || !tab.past[0].places.paths["device:id"] || len(tab.future) != 1 {
		t.Fatal(payload)
	}
	a := newApp()
	defer a.shutdown()
	a.cfg.HideTree = true
	a.explore(path, "", "start")
	awaitOpen(t, a)
	if !a.importTabState(tab) || !a.panes.active.quickLook || len(a.selection) != 2 || a.anchor < 0 || a.itemKey(a.anchor) != "二.txt" || a.sortBy != "date" || !a.descending || a.query != "txt" || a.v.ScrollDIP != 83.25 || !a.v.CanBack || !a.v.CanForward {
		t.Fatal("state not restored", payload, a.v.Status)
	}
}

func TestTabTransferRejectsInvalid(t *testing.T) {
	data := encodeTab(managerTab{at: location{file: t.TempDir(), local: true, screen: "list"}})
	if _, ok := decodeTab(data); !ok {
		t.Fatal(data)
	}
	for _, change := range [][2]string{{`"version":2`, `"version":1`}, {`"selected":[]`, `"selected":["../escape"]`}, {`"sort":"name"`, `"sort":"bad"`}, {`"scroll":0`, `"scroll":-1`}, {`"desc":false`, `"desc":null`}, {`"back":[]`, `"back":null`}, {`"kind":"folder"`, `"kind":"root"`}, {`"anchor":""`, `"anchor":"missing"`}} {
		if _, ok := decodeTab(strings.Replace(data, change[0], change[1], 1)); ok {
			t.Fatal(change)
		}
	}
}
func TestTabTransferBuffer(t *testing.T) {
	data := strings.Repeat("页🌐", 18000)
	units, _ := syscall.UTF16FromString(data)
	calls := 0
	got := takeTabPayload(func(out []uint16) uintptr {
		calls++
		if len(out) >= len(units) {
			copy(out, units)
		}
		return uintptr(len(units))
	})
	if calls != 2 || got != data {
		t.Fatal(calls, len(got))
	}
	if takeTabPayload(func([]uint16) uintptr { return maxTabUnits + 1 }) != "" {
		t.Fatal("oversize accepted")
	}
}
