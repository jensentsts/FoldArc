package main

import (
	"encoding/json"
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
		{Op: "pref", Text: "loop"},
		{Op: "pref", Text: "prefetch"},
		{Op: "pref", Text: "reveal"},
		{Op: "pref", Text: "format", Index: 4},
		{Op: "pref", Text: "level", Index: 3},
	} {
		a.act(c)
	}
	want := preferences{Theme: 2, Compact: true, HidePacked: true, Format: 4, Level: 3, Reveal: true}
	if got := load().cfg; got != want {
		t.Fatalf("saved %+v, want %+v", got, want)
	}
	data, err := os.ReadFile(filepath.Join(root, "settings.json"))
	must(t, err)
	var fields map[string]any
	must(t, json.Unmarshal(data, &fields))
	if len(fields) != 8 || strings.Contains(string(data), a.savedPassword) || strings.Contains(string(data), a.files[0]) {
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
	raw, err := os.ReadFile("../ui/main.uix")
	must(t, err)
	const keyed = `v-for="(c,slot) in gridLayout.Slots" :key="slot"`
	if strings.Count(string(raw), keyed) != 2 || strings.Contains(string(raw), `:key="c.Order"`) {
		t.Fatal("header and parent row require unique column keys before the first layout")
	}
}
