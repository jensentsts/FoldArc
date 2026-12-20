package main

import (
	"encoding/json"
	"foldarc/src/ui"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreferenceRoundTrip(t *testing.T) {
	root := t.TempDir()
	t.Setenv("FOLDARC_CONFIG_DIR", root)
	load := func() *app {
		a := newApp()
		a.loadPreferences()
		if a.v.Failed {
			t.Fatal(a.v.Status)
		}
		return a
	}
	a := load()
	if a.cfg != defaults() {
		t.Fatal(a.cfg)
	}
	a.savedPassword = "test-password"
	a.files = []string{"private-file.zip"}
	for _, c := range []command{
		{Op: "pref", Text: "theme", Index: 2},
		{Op: "pref", Text: "compact"},
		{Op: "pref", Text: "packed"},
		{Op: "pref", Text: "newTabRoot"},
		{Op: "pref", Text: "loop"},
		{Op: "pref", Text: "prefetch"},
		{Op: "pref", Text: "reveal"},
		{Op: "pref", Text: "revealPack"}, {Op: "pref", Text: "revealInApp"},
		{Op: "pref", Text: "format", Index: 4},
		{Op: "pref", Text: "level", Index: 3},
	} {
		a.act(c)
	}
	want := preferences{Theme: 2, Compact: true, HidePacked: true, Format: 4, Level: 3, Reveal: true, RevealPack: true, RevealInApp: true}
	if got := load().cfg; got != want {
		t.Fatalf("saved %+v, want %+v", got, want)
	}
	data, err := os.ReadFile(filepath.Join(root, "settings.json"))
	must(t, err)
	var fields map[string]any
	must(t, json.Unmarshal(data, &fields))
	if len(fields) != 11 || fields["NewTabRoot"] != false || strings.Contains(string(data), a.savedPassword) || strings.Contains(string(data), a.files[0]) {
		t.Fatal("unexpected session data in settings")
	}

	a.configure("format", 1)
	if a.cfg.Level != 0 || a.cfg.Format != 1 {
		t.Fatal("invalid store mode for zstd")
	}
	before := a.cfg
	a.configure("level", 3)
	if !a.v.Failed || load().cfg != before || a.cfg != before {
		t.Fatal("invalid option applied")
	}
	a.configure("reset", 0)
	if a.v.Failed || a.cfg != defaults() || load().cfg != defaults() {
		t.Fatal("reset")
	}
}

func TestPreferenceRecovery(t *testing.T) {
	t.Setenv("FOLDARC_CONFIG_DIR", t.TempDir())
	file, err := configPath()
	must(t, err)
	for _, bad := range []string{"{", `{"Theme":7}`, `{"Format":-1}`, `{"Format":1,"Level":3}`} {
		must(t, os.WriteFile(file, []byte(bad), 0600))
		a := newApp()
		a.loadPreferences()
		if !a.v.Failed || a.cfg != defaults() {
			t.Fatal(bad)
		}
	}
	must(t, os.WriteFile(file, []byte(`{"Theme":1}`), 0600))
	a := newApp()
	a.loadPreferences()
	if a.v.Failed || a.cfg.Theme != 1 || !a.cfg.Prefetch || !a.cfg.Loop {
		t.Fatal(a.cfg)
	}
}

func TestGalleryPreferences(t *testing.T) {
	t.Setenv("FOLDARC_CONFIG_DIR", t.TempDir())
	a := newApp()
	defer a.shutdown()
	a.configure("prefetch", 0)
	a.configure("loop", 0)
	a.open(images(t), "")
	loaded := func() bool { return a.current != nil && a.current.pos == a.pos && a.v.Dimensions != "" }
	waitView(t, a, loaded)
	a.worker.Lock()
	count := len(a.cache.recent)
	a.worker.Unlock()
	if count != 1 || a.v.Prev || !a.v.Next || a.pos != 0 {
		t.Fatal("unexpected prefetch or navigation", count, a.pos)
	}
	a.act(command{Op: "step", Index: -1})
	if a.pos != 0 {
		t.Fatal("wrapped with loop off")
	}
	a.configure("loop", 0)
	if !a.v.Prev {
		t.Fatal("previous button still disabled")
	}
	a.act(command{Op: "step", Index: -1})
	waitView(t, a, loaded)
	if a.pos != 2 {
		t.Fatal("loop did not wrap")
	}
	a.configure("loop", 0)
	if !a.v.Prev || a.v.Next {
		t.Fatal("wrong last-page controls")
	}
	a.act(command{Op: "step", Index: 1})
	if a.pos != 2 {
		t.Fatal("wrapped past last page")
	}
}

func TestSettingsHeaderDoesNotRepeatTaskStatus(t *testing.T) {
	raw, err := os.ReadFile("../ui/main.uix")
	must(t, err)
	_, start, found := strings.Cut(string(raw), `id="backSettings"`)
	header, _, end := strings.Cut(start, `class="settingsDivider"`)
	if !found || !end || strings.Contains(header, "v.Status") {
		t.Fatal("global task results must not follow the user between settings tabs")
	}
}

func TestCleanupFeedbackStaysOnItsPanel(t *testing.T) {
	a := newShelfTest(t)
	a.act(command{Op: "settings"})
	a.act(command{Op: "tab", Index: 3})
	a.cleanupComplete()
	if a.v.Plugins == nil || !a.v.Plugins.Cleaned || a.v.Status != "就绪" {
		t.Fatal("missing cache feedback", a.v.Status)
	}
	a.act(command{Op: "tab", Index: 5})
	if a.v.Plugins == nil || a.v.Plugins.Cleaned {
		t.Fatal("cache feedback leaked into the plugin page")
	}
	a.v.Settings = 0
	a.cleanupComplete()
	if a.v.Status != "清理完成" {
		t.Fatal("missing file list feedback")
	}
}

func TestMarkupIcons(t *testing.T) {
	raw, err := os.ReadFile("../ui/main.uix")
	must(t, err)
	if strings.Contains(nativeMarkup(string(raw)), "<!--@") {
		t.Fatal("unknown icon in native markup")
	}
}

// The bootstrap columns have no Order until the first layout. Duplicate keys
// can orphan Core UI bindings when the first real set of columns replaces them.
func TestNativeColumnSlotKeys(t *testing.T) {
	raw, err := os.ReadFile("../ui/browser.uix")
	must(t, err)
	const keyed = `v-for="(c,slot) in gridLayout.Slots" :key="slot"`
	if strings.Count(string(raw), keyed) != 2 || strings.Contains(string(raw), `:key="c.Order"`) {
		t.Fatal("header and parent row require unique column keys before the first layout")
	}
}

func TestListRowMetrics(t *testing.T) {
	for _, c := range []struct {
		mode, zoom     int
		compact, tight bool
		height, gap    int
	}{
		{0, 0, false, false, 38, 4},
		{0, 100, false, true, 34, 0},
		{1, 100, false, false, 36, 4},
		{0, 100, true, false, 30, 4},
		{1, 100, true, true, 26, 0},
		{0, 150, false, false, 55, 4},
		{0, 70, true, false, 28, 4},
	} {
		p := preferences{Compact: c.compact, TiledTight: c.tight}
		p.Table.Mode, p.Table.Zoom = c.mode, c.zoom
		if h, gap := p.listRowMetrics(); h != c.height || gap != c.gap {
			t.Errorf("row metrics %+v: got height %d, gap %d", c, h, gap)
		}
	}
}

func TestSettingsReturnRestoresSplitLocation(t *testing.T) {
	a := newShelfTest(t)
	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, "current.txt"), []byte("text"), 0600))
	a.explore(dir, "", "start")
	awaitOpen(t, a)
	a.act(command{Op: "paneSplit"})
	a.act(command{Op: "select", Index: a.order[0]})
	active, peer := a.panes.active, a.panes.peerTab()
	a.act(command{Op: "settings"})
	a.act(command{Op: "tab", Index: 5})
	a.pluginDetail = 1
	a.act(command{Op: "settingsReturn"})
	awaitOpen(t, a)
	if a.v.Settings != 0 || a.pluginDetail != 0 || a.b.file != dir || a.panes.active != active || a.panes.peerTab() != peer || len(a.selection) != 1 {
		t.Fatalf("lost browsing state after leaving plugin details: %v / %v", a.v.Settings, a.paneModel())
	}
}

func TestToolbarNavigationAndFloatingProgress(t *testing.T) {
	// Verify the composed page, including the shared text-action controls.
	layout := ui.Desktop
	if strings.Count(layout, `id="statusArea"`) != 1 || !strings.Contains(layout, `<div id="statusArea" class="statusArea" v-show="!v.Settings && v.Screen!='home'">`) {
		t.Fatal("settings must reclaim the entire footer")
	}
	_, bottom, _ := strings.Cut(layout, `id="statusArea"`)
	footer, overlay, ok := strings.Cut(bottom, `<div class="taskRail" hit-transparent="true">`)
	if !ok || !strings.Contains(footer, `id="lookupNext"`) || !strings.Contains(footer, `id="cancel"`) ||
		!strings.Contains(layout, `.taskRail{position:absolute;left:0;bottom:0;width:100%;height:3px;`) ||
		!strings.Contains(overlay, `id="taskFill" class="taskFill" hit-transparent="true"`) ||
		!strings.HasSuffix(strings.TrimSpace(strings.ReplaceAll(overlay, "\r\n", "\n")), "</div>\n</div>\n</template>") {
		t.Fatal("progress must float above the bottom edge independently of the status controls")
	}
	_, bar, ok := strings.Cut(layout, `class="pathbar"`)
	if !ok {
		t.Fatal("missing navigation row")
	}
	for _, id := range []string{"treeSwitch", "backDir", "location", "copyAddress", "addressSlot", "goAddress", "paneSplit", "searchGroup", "searchBox", "query", "find", "previewSwitch"} {
		token := `id="` + id + `"`
		_, bar, ok = strings.Cut(bar, token)
		if !ok || strings.Count(layout, token) != 1 {
			t.Fatalf("%s must occur once in the navigation row in visual order", id)
		}
	}
}
