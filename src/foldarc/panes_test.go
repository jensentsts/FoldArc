package main

import (
	"archive/zip"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestManagerPaneSwitch(t *testing.T) {
	dir := t.TempDir()
	child := filepath.Join(dir, "child")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 105; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%03d.txt", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	a := newApp()
	defer a.shutdown()
	a.explore(dir, "", "start")
	awaitOpen(t, a)
	run := func(op string, id int) paneView {
		t.Helper()
		a.act(command{Op: op, Index: id})
		awaitOpen(t, a)
		if a.v.Failed {
			t.Fatalf("%s: %s", op, a.v.Status)
		}
		return a.paneModel()
	}
	first := a.paneModel().Items[0].ID
	run("select", a.order[34])
	selected := a.itemKey(a.anchor)
	a.nav.top = 30
	a.cfg.NewTabRoot = false
	m := run("paneNew", 0)
	if len(m.Items) != 2 || !m.Items[1].Active || len(a.selection) != 0 {
		t.Fatal("new tab must have a fresh selection")
	}
	second := m.Items[1].ID
	enterNamed(t, a, "child")
	run("backDir", 0)
	run("paneSelect", first)
	if a.b.file != dir || a.v.ScrollRow != 30 || len(a.selection) != 1 || a.itemKey(a.anchor) != selected || a.v.CanForward {
		t.Fatal("lost tab state or leaked forward stack")
	}
	a.act(command{Op: "paneDock", Index: second, Text: "right"})
	m = a.paneModel()
	if !m.Split || m.PeerLeft || m.PeerPages != 2 {
		t.Fatal("split layout")
	}
	m = run("paneNext", 0)
	if m.PeerPage != 2 || len(m.PeerRows) == 0 {
		t.Fatal("second page")
	}
	picked := m.PeerRows[0].Name
	m = run("panePick", m.PeerRows[0].ID)
	if !m.PeerLeft || !m.Items[1].Active || a.itemKey(a.anchor) != picked || !a.v.CanForward {
		t.Fatal("focus changed physical sides or lost history")
	}
	run("forwardDir", 0)
	if a.b.file != child {
		t.Fatal("forward on second tab")
	}
	m = run("paneClose", second)
	if m.Split || len(m.Items) != 1 || a.b.file != dir || a.itemKey(a.anchor) != selected {
		t.Fatal("close active")
	}
}

func TestManagerPeerRecovery(t *testing.T) {
	dir := t.TempDir()
	child := filepath.Join(dir, "child")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	a := newApp()
	defer a.shutdown()
	a.explore(dir, "", "start")
	awaitOpen(t, a)
	a.act(command{Op: "paneSplit"})
	m := a.paneModel()
	a.act(command{Op: "paneOpen", Index: m.PeerRows[0].ID})
	awaitOpen(t, a)
	if a.b.file != child || !a.paneModel().PeerLeft {
		t.Fatal("peer directory did not open on right")
	}
	a.act(command{Op: "paneActivate"})
	awaitOpen(t, a)
	if err := os.Remove(child); err != nil {
		t.Fatal(err)
	}
	a.act(command{Op: "paneClose", Index: m.Items[0].ID})
	deadline := time.Now().Add(10 * time.Second)
	for a.v.Busy && time.Now().Before(deadline) {
		a.drain()
		time.Sleep(time.Millisecond)
	}
	m = a.paneModel()
	if !a.v.Failed || len(m.Items) != 2 || !m.Items[0].Active || a.b.file != dir {
		t.Fatal("failed close must be atomic")
	}
	a.act(command{Op: "paneClose", Index: m.Items[1].ID})
	if a.paneModel().Split || len(a.panes.tabs) != 1 {
		t.Fatal("cannot close missing peer")
	}
}

func TestManagerPaneRechecksFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "b.txt")
	if err := os.WriteFile(path, []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	a := newApp()
	defer a.shutdown()
	a.explore(dir, "", "start")
	awaitOpen(t, a)
	a.act(command{Op: "paneSplit"})
	m := a.paneModel()
	a.act(command{Op: "panePick", Index: m.PeerRows[0].ID})
	awaitOpen(t, a)
	a.act(command{Op: "paneActivate"})
	awaitOpen(t, a)
	if err := os.WriteFile(path, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	a.act(command{Op: "paneActivate"})
	awaitOpen(t, a)
	if len(a.order) != 2 || len(a.selection) != 0 || a.anchor != -1 {
		t.Fatal("stale selection followed an index or changed file")
	}
	a.act(command{Op: "paneSplit"})
	if a.paneModel().Split || len(a.panes.tabs) != 2 {
		t.Fatal("leaving split should keep both tabs")
	}
}

func TestManagerPaneIndependentGroupLifecycle(t *testing.T) {
	dir := t.TempDir()
	child := filepath.Join(dir, "child")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	a := newApp()
	defer a.shutdown()
	a.explore(dir, "", "start")
	awaitOpen(t, a)
	run := func(op string, id int, side string) paneView {
		t.Helper()
		a.act(command{Op: op, Index: id, Text: side})
		awaitOpen(t, a)
		if a.v.Failed {
			t.Fatalf("%s: %s", op, a.v.Status)
		}
		m := a.paneModel()
		// A shared background spans each pair, even while another group is active.
		for i := 0; i < len(m.Items); i++ {
			if m.Items[i].Part == 0 {
				continue
			}
			if m.Items[i].Part != 1 || i+1 == len(m.Items) || m.Items[i+1].Part != 2 {
				t.Fatalf("%s: broken tab pair at %d: %+v", op, i, m.Items)
			}
			i++
		}
		return m
	}
	first := a.paneModel().Items[0].ID
	a.cfg.NewTabRoot = false
	second := run("paneNew", 0, "").Items[1].ID
	enterNamed(t, a, "child")
	m := run("paneSplit", 0, "")
	if len(m.Items) != 3 || !m.Items[1].Active || m.Items[0].Part != 0 || !m.Items[2].Peer || m.PeerSide != "Right" || a.panes.peerTab().at.file != child {
		t.Fatalf("split must create a fresh peer in the active directory: %+v", m)
	}
	third := m.Items[2].ID
	if m.Ratio != 500 || run("paneResize", third, "357").Ratio != 357 ||
		run("paneActivate", 0, "").Ratio != 357 || run("paneResize", third, "800").Ratio != 357 ||
		run("paneActivate", 0, "").Ratio != 357 || run("paneResize", third, "1000").Ratio != 357 {
		t.Fatal("ratio must follow the pair and reject stale or invalid commands")
	}
	if m = run("paneSelect", first, ""); m.Split || m.Items[1].Part != 1 || m.Items[2].Part != 2 || a.b.file != dir {
		t.Fatal("switching away lost group")
	}
	m = run("paneSplit", 0, "")
	if m.Ratio != 500 || len(m.Items) != 4 || len(a.panes.groups) != 2 || m.Items[0].ID != first || !m.Items[1].Peer {
		t.Fatal("second pair reused another tab")
	}
	fourth := m.Items[1].ID
	m = run("paneDock", fourth, "top")
	if m.PeerSide != "Top" || m.Items[0].ID != fourth || len(m.Items) != 4 {
		t.Fatal("reorient changed identities")
	}
	m = run("paneSelect", third, "")
	if m.PeerSide != "Left" || a.panes.peerTab().id != second || a.b.file != child {
		t.Fatal("first group was disturbed")
	}
	m = run("paneSplit", 0, "")
	if m.Split || len(m.Items) != 4 || len(a.panes.groups) != 1 || a.panes.active.id != third || m.Items[2].Part != 0 || m.Items[3].Part != 0 {
		t.Fatal("unsplit closed or switched a tab")
	}
	m = run("paneSelect", first, "")
	if m.PeerSide != "Top" || a.panes.peerTab().id != fourth {
		t.Fatal("unrelated group was unbound")
	}
	m = run("paneClose", fourth, "")
	if m.Split || len(m.Items) != 3 || a.panes.active.id != first {
		t.Fatal("closed more than the requested tab")
	}
	for len(a.panes.tabs) < maxManagerTabs {
		run("paneNew", 0, "")
	}
	original := a.panes.active
	m = run("paneSplit", 0, "")
	if m.Split || len(m.Items) != maxManagerTabs || a.panes.active != original {
		t.Fatal("limit must preserve all existing tabs")
	}
}

func TestManagerPaneStartPreference(t *testing.T) {
	dir := t.TempDir()
	a := newApp()
	defer a.shutdown()
	a.explore(dir, "", "start")
	awaitOpen(t, a)
	first := a.paneModel().Items[0].ID
	a.act(command{Op: "paneNew"})
	awaitOpen(t, a)
	if !a.v.Collection || a.paneModel().Items[1].Icon != systemRoot().icon || a.v.CanBack {
		t.Fatal("a new tab must start cleanly at the system root")
	}
	a.act(command{Op: "paneSelect", Index: first})
	awaitOpen(t, a)
	a.act(command{Op: "paneSplit"})
	if a.panes.peerTab() == nil || a.panes.peerTab().at.file != dir || len(a.panes.tabs) != 3 {
		t.Fatal("split must ignore the new tab preference")
	}
}

func TestManagerPaneMoveKeepsPartners(t *testing.T) {
	var p managerPanes
	p.init()
	a, b, c, d := p.active, p.add(location{}), p.add(location{}), p.add(location{})
	p.bind(a, b, "bottom")
	p.move(a, 4)
	if p.tabs[0] != c || p.tabs[1] != d || p.tabs[2] != b || p.tabs[3] != a || p.active != a || p.peerTab() != b || !p.pair(a).stacked {
		t.Fatal("moving one member must preserve its binding and active identity")
	}
	p.move(c, 3)
	if p.tabs[0] != c {
		t.Fatal("split gap accepted unrelated tab")
	}
	p.move(d, 0)
	if p.tabs[0] != d || p.tabs[1] != c {
		t.Fatal("left insertion")
	}
}

func TestManagerTabImport(t *testing.T) {
	dir := t.TempDir()
	child := filepath.Join(dir, "资料")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	a := newApp()
	defer a.shutdown()
	a.explore(dir, "", "start")
	awaitOpen(t, a)
	a.paneModel()
	received := 0
	transfer := func(path string) {
		a.changePane(command{Op: "paneImport", Text: path}, func() { received++ })
		awaitOpen(t, a)
	}
	transfer(child)
	if received != 1 || len(a.panes.tabs) != 2 || a.b.file != child {
		t.Fatal("incoming location replaced the active tab")
	}
	transfer("relative")
	if received != 1 || len(a.panes.tabs) != 2 || a.b.file != child {
		t.Fatal("invalid transfer committed")
	}
}

func TestManagerPaneHeaderTargetsOriginatingTab(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "child"), 0700); err != nil {
		t.Fatal(err)
	}
	a := newApp()
	defer a.shutdown()
	a.explore(root, "", "start")
	awaitOpen(t, a)
	a.act(command{Op: "paneSplit"})
	awaitOpen(t, a)
	peer := a.paneModel().PeerID
	if peer == 0 {
		t.Fatal("missing peer identity")
	}
	a.act(command{Op: "all", TabID: peer})
	awaitOpen(t, a)
	if a.panes.active.id != peer || len(a.selection) != 1 {
		t.Fatal("peer header did not activate and select all")
	}
	a.act(command{Op: "none", TabID: peer})
	awaitOpen(t, a)
	if a.panes.active.id != peer || len(a.selection) != 1 {
		t.Fatal("stale event reached a different pane")
	}
	a.act(command{Op: "paneActivate"})
	awaitOpen(t, a)
	if len(a.selection) != 0 {
		t.Fatal("other tab inherited selection")
	}
	a.act(command{Op: "sort", TabID: peer, Text: "size"})
	awaitOpen(t, a)
	if a.panes.active.id != peer || a.v.SortKey != "size" {
		t.Fatal("peer sort not applied")
	}
}

func TestExplorerSelectionAndFolderTab(t *testing.T) {
	for _, args := range [][]string{{"/select,a,b c", "d"}, {"/e,/select,", "a,b c", "d"}, {"--select", "a,b c", "d"}} {
		paths, sel, err := explorerArgs(args)
		if err != nil || !sel || fmt.Sprint(paths) != "[a,b c d]" {
			t.Fatal(paths, sel, err)
		}
	}
	dir := t.TempDir()
	var pick []string
	for i := 0; i < 110; i++ {
		p := filepath.Join(dir, fmt.Sprintf("目录%03d", i))
		must(t, os.Mkdir(p, 0700))
		if i >= 108 {
			pick = append(pick, p)
		}
	}
	a := newApp()
	defer a.shutdown()
	a.locatePaths(pick)
	awaitOpen(t, a)
	if a.v.Selected != 2 || a.v.ScrollRow < 90 {
		t.Fatal(a.v.Selected, a.v.ScrollRow)
	}
	first := a.paneModel().Items[0].ID
	a.openFolderTab(pick[0])
	awaitOpen(t, a)
	if a.b.file != pick[0] || len(a.paneModel().Items) != 2 {
		t.Fatal(a.v.Status)
	}
	a.act(command{Op: "paneSelect", Index: first})
	awaitOpen(t, a)
	if a.v.Selected != 2 {
		t.Fatal(a.v.Selected)
	}
}

func TestSplitCompressionAndPeerToggle(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"one", "two"} {
		must(t, os.WriteFile(filepath.Join(dir, n), nil, 0600))
	}
	a := newApp()
	defer a.shutdown()
	a.explore(dir, "", "start")
	awaitOpen(t, a)
	a.act(command{Op: "paneSplit"})
	a.act(command{Op: "select", Index: a.order[0]})
	pick := func(slot int) {
		m := a.paneModel()
		a.act(command{Op: "panePick", Index: m.PeerRows[slot].ID, Text: "toggle", TabID: m.PeerID})
		awaitOpen(t, a)
	}
	pick(1)
	if a.v.Selected != 1 || len(a.compressionInputs([]string{filepath.Join(dir, "two")})) != 2 {
		t.Fatal(a.v.Selected, a.paneModel())
	}
	pick(0)
	if a.v.Selected != 0 || len(a.compressionInputs(nil)) != 1 {
		t.Fatal("peer checkbox did not deselect in one click")
	}
	pick(0)
	if a.v.Selected != 2 {
		t.Fatal(a.selection)
	}
	a.act(command{Op: "packSelection"})
	awaitOpen(t, a)
	if len(a.files) != 2 {
		t.Fatal(a.files, a.v.Status)
	}
	a.sources.draft.options.Destination = filepath.Join(t.TempDir(), "split.zip")
	a.act(command{Op: "save", Mode: "normal", Format: "zip"})
	awaitOpen(t, a)
	z, err := zip.OpenReader(a.v.Result)
	must(t, err)
	defer z.Close()
	if len(z.File) != 2 {
		t.Fatalf("got %d entries", len(z.File))
	}
	for _, name := range []string{"one", "two"} {
		file, err := z.Open(name)
		must(t, err)
		must(t, file.Close())
	}
}
