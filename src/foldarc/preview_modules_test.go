package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"foldarc/src/plugins"
)

// Mirror the production helper dispatch so tests exercise process creation,
// cancellation, both byte streams and the guest, without mocking the VM.
func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == "--foldarc-extension-host" && os.Getenv("FOLDARC_TEST_PROVIDERS") == "1" {
		main()
		return
	}
	if len(os.Args) == 2 && (os.Args[1] == "--plugin-check" || os.Args[1] == "--plugin-preview") {
		if !previewWorker(os.Args[1] == "--plugin-check") {
			os.Exit(3)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestPreviewPackageLifecycle(t *testing.T) {
	a := newShelfTest(t)
	a.act(command{Op: "shelfSettings"})
	file := filepath.Join("..", "..", "docs", "examples", "hex-preview.faplug")
	a.installPluginFile([]string{file})
	awaitOpen(t, a)
	if a.cfg.modules == nil || a.cfg.modules[0] == nil {
		t.Fatalf("install: %s %s", a.v.Status, a.plugins.notice)
	}
	if _, m := a.cfg.moduleFor("bin"); m != nil {
		t.Fatal("untrusted code enabled on install")
	}
	action := func(op string) { a.act(command{Op: "pluginPreview", Index: externalPreviewBase, Text: op}) }
	action("on")
	if _, m := a.cfg.moduleFor("bin"); m == nil {
		t.Fatalf("enable: %s", a.v.Status)
	}
	restart := newApp()
	restart.loadPreferences()
	defer restart.shutdown()
	if _, m := restart.cfg.moduleFor("dat"); m == nil {
		t.Fatal("missing after restart")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "sample.bin"), []byte{0, 65, 255, 13}, 0600); err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(t.TempDir(), "archive.zip")
	if err := os.WriteFile(zipPath, previewZip(t, map[string]string{"sample.bin": string([]byte{0, 65, 255, 13})}), 0600); err != nil {
		t.Fatal(err)
	}
	for _, archive := range []bool{false, true} {
		var b *book
		var err error
		if archive {
			b, err = openBook(t.Context(), zipPath, "")
		} else {
			b, err = readDirectory(t.Context(), dir)
		}
		if err != nil {
			t.Fatal(err)
		}
		d := &previewData{ext: "bin", options: restart.cfg}
		err = d.load(t.Context(), b, 0)
		b.Close()
		if err != nil || !d.Selectable || !strings.Contains(d.Plain, "00 41 FF 0D") || !strings.Contains(d.Info, "Hex View") {
			t.Fatalf("archive=%t: %q (%q) %v", archive, d.Plain, d.Info, err)
		}
	}
	action("off")
	if _, m := a.cfg.moduleFor("bin"); m != nil {
		t.Fatal("still active")
	}
	action("remove")
	path, _ := previewSlot(0)
	if _, e := os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("not uninstalled", e)
	}
	a.installPreviewModule("", []byte("bad"))
	deadline := time.Now().Add(3 * time.Second)
	for a.v.Busy && time.Now().Before(deadline) {
		a.drain()
		time.Sleep(time.Millisecond)
	}
	if a.v.Busy || !a.v.Failed || a.cfg.modules[0] != nil {
		t.Fatal("bad plugin installed")
	}
}

func TestPreviewSwitches(t *testing.T) {
	a := newShelfTest(t)
	a.act(command{Op: "shelfSettings"})
	act := func(id int, op string) { t.Helper(); a.act(command{Op: "pluginPreview", Index: id, Text: op}) }
	act(kicadID, "off")
	if a.cfg.previewOn(kicadID) || !a.cfg.previewOn(drawingID) {
		t.Fatal("shared state")
	}
	act(drawingID, "remove")
	act(kicadID, "on")
	if a.cfg.previewOn(drawingID) || !a.cfg.previewOn(kicadID) {
		t.Fatal("independent states")
	}
	act(drawingID, "install")
	act(drawingID, "on")
	if !a.cfg.previewOn(drawingID) {
		t.Fatal("not reinstalled")
	}
	dir := t.TempDir()
	if e := os.WriteFile(filepath.Join(dir, "board.kicad_pcb"), []byte("(kicad_pcb (gr_rect (start 1 1) (end 40 20)) (segment (start 2 4) (end 25 18)))"), 0600); e != nil {
		t.Fatal(e)
	}
	b, err := readDirectory(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	a.cfg.DisableSystemPreview = true
	d := &previewData{ext: "kicad_pcb", options: a.cfg}
	if err = d.load(t.Context(), b, 0); err != nil || d.frame == nil {
		t.Fatal("render", err)
	}
	act(kicadID, "off")
	d = &previewData{ext: "kicad_pcb", options: a.cfg}
	if err = d.load(t.Context(), b, 0); err == nil || d.frame != nil {
		t.Fatal("disabled plugin rendered")
	}
	a.act(command{Op: "tab", Index: 4})
	a.act(command{Op: "pref", Index: 1, Text: "wheelZoom"})
	a.act(command{Op: "pref", Index: 1, Text: "wheelZoom"})
	if !a.cfg.WheelZoom {
		t.Fatal("non-idempotent choice")
	}
}

func TestRegisteredPreviewSettings(t *testing.T) {
	a := newShelfTest(t)
	a.cfg.DisableSystemPreview = true
	a.act(command{Op: "settings"})
	tab := func(index int) { a.act(command{Op: "tab", Index: index}) }
	change := func(id int, op string) { a.act(command{Op: "pluginPreview", Index: id, Text: op}) }
	tab(4)
	assertDrawing := func(enabled bool) {
		t.Helper()
		rows := a.present().PreviewToggles
		if len(rows) != 1 || rows[0].ID != drawingID || rows[0].Setting == "" || rows[0].Enabled != enabled {
			t.Fatalf("registered switches: %+v", rows)
		}
	}
	assertDrawing(true)
	change(officeID, "previewOff") // unregistered
	change(drawingID, "remove")    // management commands belong on the plugin tab
	assertDrawing(true)
	if !a.cfg.previewOn(officeID) {
		t.Fatal("unregistered provider changed")
	}
	change(drawingID, "previewOff")
	assertDrawing(false)
	if !a.cfg.previewOn(kicadID) {
		t.Fatal("drawing switch disabled KiCad")
	}
	restart := newApp()
	restart.loadPreferences()
	defer restart.shutdown()
	if restart.cfg.previewOn(drawingID) || !restart.cfg.previewOn(kicadID) {
		t.Fatal("lost independent states on restart")
	}
	file := filepath.Join(t.TempDir(), "drawings.zip")
	must(t, os.WriteFile(file, previewZip(t, map[string]string{
		"circle.dxf": "0\nCIRCLE\n10\n5\n20\n6\n40\n3\n0\nEOF\n",
		"board.gbr":  "X120Y200D02*X300Y400D01*",
	}), 0600))
	b, err := openBook(t.Context(), file, "")
	must(t, err)
	defer b.Close()
	tab(5)
	if row := a.present().Plugins.Previews[2]; !row.Enabled || !row.Muted {
		t.Fatal("a preview preference disabled its plugin or lost the paused hint")
	}
	for id, e := range b.items {
		d := previewData{ext: strings.TrimPrefix(filepath.Ext(e.name), "."), options: a.cfg}
		d.options.OfficeGraphics = true
		if err = d.load(t.Context(), b, id); err == nil || err.Error() != "工程图预览已关闭" || d.frame != nil {
			t.Fatalf("disabled %s: %v", e.name, err)
		}
	}
	change(drawingID, "off")
	restart.act(command{Op: "shelfSettings"})
	restart.act(command{Op: "tab", Index: 4})
	if len(restart.present().PreviewToggles) != 0 {
		t.Fatal("stale window kept a disabled preview setting")
	}
	tab(4)
	if len(a.present().PreviewToggles) != 0 {
		t.Fatal("disabled provider still contributes settings")
	}
	change(drawingID, "previewOn")
	change(drawingID, "on")
	if a.cfg.previewActive(drawingID) {
		t.Fatal("stale event granted permission")
	}
	tab(5)
	change(drawingID, "on")
	restart.act(command{Op: "refreshPreviewOptions"})
	if rows := restart.present().PreviewToggles; len(rows) != 1 || rows[0].Enabled {
		t.Fatal("window activation did not restore the muted option")
	}
	tab(4)
	assertDrawing(false)
	change(drawingID, "previewOn")
	assertDrawing(true)
	for id, e := range b.items {
		d := previewData{ext: strings.TrimPrefix(filepath.Ext(e.name), "."), options: a.cfg}
		if err = d.load(t.Context(), b, id); err != nil || d.frame == nil {
			t.Fatalf("enabled %s: %v", e.name, err)
		}
	}
	tab(5)
	change(drawingID, "remove")
	tab(4)
	if len(a.present().PreviewToggles) != 0 {
		t.Fatal("stale switch after uninstall")
	}
	change(drawingID, "on")
	if a.cfg.previewOn(drawingID) {
		t.Fatal("uninstalled provider enabled")
	}
	tab(5)
	change(drawingID, "install")
	tab(4)
	if len(a.present().PreviewToggles) != 0 {
		t.Fatal("reinstall must not auto-register")
	}
	tab(5)
	change(drawingID, "on")
	tab(4)
	assertDrawing(true)
}

func TestBuiltInOfficePreview(t *testing.T) {
	a := newShelfTest(t)
	a.cfg.DisableSystemPreview = true
	a.act(command{Op: "shelfSettings"})
	if r := a.previewRows(&shelfPanel{toolsReady: true, Expanded: officeID})[0]; !r.Enabled || r.Full || r.Path != "" || r.PathHint == "" || a.cfg.OfficeGraphics {
		t.Fatal("Office cannot start independently of LibreOffice", r)
	}
	file := filepath.Join(t.TempDir(), "note.docx")
	must(t, os.WriteFile(file, previewZip(t, map[string]string{"word/document.xml": "<document><p><t>FoldArc</t></p></document>"}), 0600))
	b, err := readDirectory(t.Context(), filepath.Dir(file))
	must(t, err)
	defer b.Close()
	for _, op := range []string{"off", "on", "remove", "install", "on"} {
		a.act(command{Op: "pluginPreview", Index: officeID, Text: op})
		d := previewData{ext: "docx", options: a.cfg}
		err = d.load(t.Context(), b, 0)
		if op == "on" {
			if err != nil || d.Kind != "image" || d.Pages != 1 || strings.TrimSpace(d.readContent()) != "FoldArc" || a.cfg.OfficeGraphics {
				t.Fatalf("built-in DOCX: %v", err)
			}
		} else if err == nil || err.Error() != "Office 文档预览已关闭" {
			t.Fatalf("Office state %s: %v", op, err)
		}
	}
}

func TestExternalPreviewRegistration(t *testing.T) {
	a := newShelfTest(t)
	a.act(command{Op: "shelfSettings"})
	pack, err := os.ReadFile(filepath.Join("..", "..", "docs", "examples", "hex-preview.faplug"))
	must(t, err)
	m, err := plugins.ParsePreview(pack)
	must(t, err)
	file := filepath.Join(t.TempDir(), "registered.faplug")
	manifest := `{"api":2,"id":"opt-in","name":"Custom Hex","version":"1","extensions":["bin"],"output":"text","previewToggle":true}`
	must(t, os.WriteFile(file, previewZip(t, map[string]string{"manifest.json": manifest, "preview.wasm": string(m.Module)}), 0600))
	a.installPluginFile([]string{file})
	awaitOpen(t, a)
	a.act(command{Op: "tab", Index: 4})
	change := func(op string) { a.act(command{Op: "pluginPreview", Index: externalPreviewBase, Text: op}) }
	tab := func(index int) { a.act(command{Op: "tab", Index: index}) }
	check := func(present, enabled bool) {
		t.Helper()
		rows := a.present().PreviewToggles
		if !present && len(rows) != 1 || present && (len(rows) != 2 || rows[1].Setting != "Custom Hex" || rows[1].Enabled != enabled) {
			t.Fatalf("bad external registration: %+v", rows)
		}
		if _, mod := a.cfg.moduleFor("bin"); (mod != nil) != enabled {
			t.Fatal("renderer differs from switch")
		}
	}
	check(false, false)
	change("previewOn")
	change("on")
	check(false, false)
	tab(5)
	change("on")
	tab(4)
	check(true, true)
	idx, snapshot := a.cfg.moduleFor("bin")
	change("previewOff")
	check(true, false)
	if snapshot.mayRender(idx) {
		t.Fatal("previously queued request ignored preview preference")
	}
	restart := newApp()
	restart.loadPreferences()
	defer restart.shutdown()
	if _, m := restart.cfg.moduleFor("bin"); m != nil {
		t.Fatal("lost mute on restart")
	}
	if _, m := restart.cfg.previewOwner("bin"); m == nil || m.paused {
		t.Fatal("mute revoked owner")
	}
	restart.act(command{Op: "shelfSettings"})
	restart.act(command{Op: "tab", Index: 4})
	change("previewOn")
	check(true, true)
	restart.act(command{Op: "refreshPreviewOptions"})
	if rows := restart.present().PreviewToggles; len(rows) != 2 || !rows[1].Enabled {
		t.Fatal("stale external preview preference after window activation")
	}
	tab(5)
	change("off")
	restart.act(command{Op: "refreshPreviewOptions"})
	if len(restart.present().PreviewToggles) != 1 {
		t.Fatal("stale window kept an external control after revocation")
	}
	tab(4)
	check(false, false)
	tab(5)
	change("on")
	_, mod := a.cfg.moduleFor("bin")
	a.pauseModule(&previewData{ext: "bin", failedModule: mod})
	tab(4)
	check(false, false)
	tab(5)
	change("remove")
	tab(4)
	check(false, false)
}

func TestPluginFaultAndCancellation(t *testing.T) {
	pack, err := os.ReadFile(filepath.Join("..", "..", "docs", "examples", "hex-preview.faplug"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = plugins.ParsePreview(pack); err != nil {
		t.Fatal(err)
	}
	a := newShelfTest(t)
	m, err := parsePreviewModule(pack)
	if err != nil {
		t.Fatal(err)
	}
	m.enabled = true
	a.cfg.modules = &previewModules{m}
	d := &previewData{ext: "bin", options: a.cfg}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if d.renderModule(ctx, m, []byte{1}) || d.failedModule != nil {
		t.Fatal("cancellation treated as a fault")
	}
	m.pack = []byte("corrupt")
	if d.renderModule(t.Context(), m, []byte{1}) || d.failedModule != m {
		t.Fatal("worker failure not isolated")
	}
	a.pauseModule(d)
	if _, v := a.cfg.moduleFor("bin"); v != nil {
		t.Fatal("guest still running")
	}
	if !m.enabled || m.paused {
		t.Fatal("modified an in-flight snapshot")
	}
}

func TestNavigationDoesNotWaitForDecoder(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "image.png"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	b, err := readDirectory(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for i := 0; i < cap(renderSlots); i++ {
		renderSlots <- struct{}{}
	}
	defer func() {
		for i := 0; i < cap(renderSlots); i++ {
			<-renderSlots
		}
	}()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	read, done := make(chan struct{}), make(chan error, 1)
	go func() { d := &previewData{ext: "png"}; done <- d.loadContent(ctx, b, 0, func() { close(read) }) }()
	select {
	case <-read:
	case <-time.After(time.Second):
		t.Fatal("reader held while waiting for renderer")
	}
	stop()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cancel failed")
	}
}
