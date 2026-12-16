package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPreviewGrants(t *testing.T) {
	a := newShelfTest(t)
	a.act(command{Op: "shelfSettings"})
	p := a.v.Plugins
	if p == nil || p.toolsReady || p.previewTool != "" || p.ClipPath != "" || p.StationPath != "" {
		t.Fatal("listing plugins requested data or a converter")
	}
	// A name on disk is not a grant. This fixture is never executed.
	tool := filepath.Join(t.TempDir(), "soffice.exe")
	must(t, os.WriteFile(tool, []byte("test only"), 0600))
	if a.changePreviewProvider(officeID, "full") == nil {
		t.Fatal("authorized a converter from outside its settings")
	}
	a.v.Plugins = &shelfPanel{Expanded: officeID, toolsReady: true, previewTool: tool}
	if a.cfg.converterPath("docx") != "" || a.changePreviewProvider(drawingID, "full") == nil ||
		a.changePreviewProvider(kicadID, "full") == nil {
		t.Fatal("wrong provider or implicit authorization")
	}
	must(t, a.changePreviewProvider(officeID, "full"))
	granted := a.cfg
	if granted.converterPath("docx") != tool {
		t.Fatal("explicit grant ignored")
	}
	for _, ext := range []string{"dxf", "gbr", "kicad_sch", "pdf", "docx dotx", ""} {
		if granted.converterPath(ext) != "" {
			t.Fatal("converter authorized for", ext)
		}
	}
	must(t, a.changePreviewProvider(officeID, "off"))
	must(t, a.changePreviewProvider(officeID, "on"))
	if granted.converterPath("docx") != "" || a.cfg.externalPreviewEnabled(officeID) || a.cfg.converterPath("docx") != "" {
		t.Fatal("revoked permission reused")
	}
	legacy := granted
	legacy.PreviewPlugins.OfficePath = ""
	if legacy.externalPreviewEnabled(officeID) {
		t.Fatal("legacy preference allowed PATH lookup")
	}
}

func TestPluginRevocation(t *testing.T) {
	a := newShelfTest(t)
	a.act(command{Op: "shelfSettings"})
	stale := newApp()
	defer stale.shutdown()
	stale.loadPreferences()
	must(t, a.changePreviewProvider(drawingID, "remove"))
	must(t, a.changePreviewProvider(kicadID, "off"))
	a.act(command{Op: "plugin", Index: stationID, Text: "on"})
	active := a.cfg
	if !active.mayPrune(stationID) {
		t.Fatal("live provider cannot enforce retention")
	}
	a.act(command{Op: "plugin", Index: stationID, Text: "remove"})
	if active.mayPrune(stationID) || stale.cfg.mayPreview(drawingID) || stale.cfg.mayPreview(kicadID) {
		t.Fatal("another window retained revoked plugin access")
	}
	for _, cmd := range []command{
		{Op: "plugin", Index: stationID, Text: "on"},
		{Op: "pluginQuota", Index: stationID, Text: "2048"},
		{Op: "pluginDetail", Index: stationID},
		{Op: "shelfFolder", Index: stationID},
		{Op: "shelfClear", Index: stationID},
		{Op: "shelfOpen", Index: stationID},
	} {
		a.act(cmd)
	}
	if a.v.Dialog != nil || a.v.Busy || a.pluginDetail != 0 || a.cfg.plugin(stationID).State != removed {
		t.Fatal("removed station still accessible")
	}
	if a.changePreviewProvider(drawingID, "on") == nil {
		t.Fatal("reactivated a removed renderer")
	}
	for _, key := range []string{"theme", "reset"} {
		stale.configure(key, 2)
		saved, ok := storedProviderSettings()
		if !ok || !saved.removedPreview(drawingID) || saved.previewOn(kicadID) || saved.Station.State != removed {
			t.Fatal(key, "overwrote a disabled or uninstalled plugin")
		}
	}
	a.act(command{Op: "plugin", Index: stationID, Text: "install"})
	if a.cfg.plugin(stationID).State != installedOff {
		t.Fatal("reinstall enabled station")
	}
}

func TestResetClosesDisabledShelf(t *testing.T) {
	a := newShelfTest(t)
	a.act(command{Op: "shelfSettings"})
	a.act(command{Op: "plugin", Index: stationID, Text: "on"})
	a.openShelf(stationID)
	awaitOpen(t, a)
	if !a.mountedShelf(stationID) {
		t.Fatal("test shelf not active")
	}
	a.configure("reset", 0)
	if a.cfg.enabled(stationID) || a.v.Shelf != 0 || a.b != nil && a.b.shelf != nil {
		t.Fatal("disabled shelf remained open")
	}
}

func TestShelfCapabilities(t *testing.T) {
	a := newShelfTest(t)
	if a.cfg.permitsShelf(clipID, "history.read") || a.cfg.permitsShelf(stationID, "files.import") {
		t.Fatal("installed plugin implicitly activated")
	}
	p := a.cfg
	p.Station.State, p.Clip.State = activated, activated
	if !p.permitsShelf(stationID, "files.import") || !p.permitsShelf(stationID, "paste.user") ||
		p.permitsShelf(stationID, "history.read") || p.permitsShelf(stationID, "clipboard.restore") ||
		p.permitsShelf(clipID, "files.import") || p.permitsShelf(clipID, "paste.user") ||
		p.permitsShelf(stationID, "history.paths") || p.permitsShelf(clipID, "history.paths") != historyAvailable ||
		p.permitsShelf(clipID, "history.read") != historyAvailable {
		t.Fatal("provider capabilities crossed roles")
	}
	// Even a valid bundled declaration is not a way to request history
	// when placed in a user-controlled manual slot.
	p.extra = &userCatalog{}
	p.extra.slots[0] = userPlugin{Manifest: shelves[clipID], Enabled: true}
	if p.enabled(len(shelves)) || p.provider(len(shelves)).ID != "" {
		t.Fatal("manual plugin acquired a clipboard identity")
	}
	if _, err := p.store(len(shelves)); err == nil {
		t.Fatal("manual plugin mapped clipboard storage")
	}
}

func TestPluginIdentity(t *testing.T) {
	for _, name := range []string{"工程图预览", "Drawing previews", "Office 文書", "系统预览、缩略图与 PDF", "Mouse wheel", "KiCad CLI", "一時保管"} {
		if !reservedPluginIdentity("sample", name) {
			t.Fatal("plugin can impersonate", name)
		}
	}
	if !reservedPluginIdentity("drawings", "sample") || reservedPluginIdentity("hex-view", "Hex View") {
		t.Fatal("incorrect plugin identity rule")
	}
}

func TestPreviewSlotRevoked(t *testing.T) {
	a := newShelfTest(t)
	a.act(command{Op: "shelfSettings"})
	a.installPluginFile([]string{filepath.Join("..", "..", "docs", "examples", "hex-preview.faplug")})
	awaitOpen(t, a)
	must(t, a.changePreviewModule(0, "on"))
	i, m := a.cfg.moduleFor("bin")
	if !m.mayRender(i) {
		t.Fatal("enabled package blocked")
	}
	must(t, a.changePreviewModule(i, "off"))
	if m.mayRender(i) {
		t.Fatal("queued preview still authorized")
	}
	must(t, a.changePreviewModule(i, "remove"))
	if m.mayRender(i) {
		t.Fatal("deleted decoder still authorized")
	}
}
